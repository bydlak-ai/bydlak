#!/usr/bin/env python3
"""A scripted stand-in for a model provider, for dry runs and selftests.

It speaks just enough of the Anthropic Messages API (``POST /v1/messages``)
and the OpenAI Chat Completions API (``POST /v1/chat/completions``), streaming
(SSE) or not, to drive an agent through a fixed script:

1. ``grep`` for a phrase that is not in the code (an exploratory call, the
   kind automatic help attaches search hits to);
2. ``search_code`` for the same intent when the request offers that tool,
   else ``find`` for source files;
3. a final text answer.

The step is the number of tool results already in the conversation, so the
script is stateless and every run of an arm sees the same calls. Usage is
reported in each provider's own shape, with input tokens estimated as request
bytes / 4, so the metering proxy has real numbers to total. No model is
called and nothing leaves the machine.

    fake_provider.py [--port 0] [--ready-file F]

Prints ``{"url": ...}`` on stdout once listening (and writes it to
``--ready-file``). Binds loopback only.
"""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import sys
import threading

PHRASE = "retry delay backoff"
ANSWER = "The retry delay is computed by `backoff` in retry.py; it doubles the base delay per attempt."


def step_calls(step, tool_names):
    """The (name, args) tool calls for a step, or None for the final answer."""
    if step == 0:
        return [("grep", {"pattern": PHRASE})]
    if step == 1:
        if "search_code" in tool_names:
            return [("search_code", {"query": PHRASE + " schedule"})]
        return [("find", {"pattern": "*.py"})]
    return None


def anthropic_step(body):
    n = 0
    for m in body.get("messages", []):
        if isinstance(m.get("content"), list):
            n += sum(1 for b in m["content"] if isinstance(b, dict) and b.get("type") == "tool_result")
    return n, {t.get("name") for t in body.get("tools", []) or []}


def openai_step(body):
    n = sum(1 for m in body.get("messages", []) if m.get("role") == "tool")
    names = set()
    for t in body.get("tools", []) or []:
        names.add((t.get("function") or {}).get("name") or t.get("name"))
    return n, names


def sse(event, data):
    head = f"event: {event}\n" if event else ""
    return (head + "data: " + json.dumps(data) + "\n\n").encode()


def anthropic_response(body, raw_len):
    step, names = anthropic_step(body)
    calls = step_calls(step, names)
    in_tok, out_tok = max(raw_len // 4, 1), 12 + 8 * step
    usage = {"input_tokens": in_tok, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0,
             "output_tokens": out_tok}
    blocks = ([{"type": "tool_use", "id": f"toolu_fake_{step}_{i}", "name": n, "input": a}
               for i, (n, a) in enumerate(calls)] if calls else [{"type": "text", "text": ANSWER}])
    stop = "tool_use" if calls else "end_turn"
    msg = {"id": f"msg_fake_{step}", "type": "message", "role": "assistant", "model": body.get("model"),
           "content": blocks, "stop_reason": stop, "stop_sequence": None, "usage": usage}
    if not body.get("stream"):
        return "application/json", [json.dumps(msg).encode()]
    start = dict(msg, content=[], stop_reason=None, usage=dict(usage, output_tokens=1))
    out = [sse("message_start", {"type": "message_start", "message": start})]
    for i, b in enumerate(blocks):
        if b["type"] == "text":
            out.append(sse("content_block_start", {"type": "content_block_start", "index": i,
                                                   "content_block": {"type": "text", "text": ""}}))
            out.append(sse("content_block_delta", {"type": "content_block_delta", "index": i,
                                                   "delta": {"type": "text_delta", "text": b["text"]}}))
        else:
            out.append(sse("content_block_start", {"type": "content_block_start", "index": i, "content_block":
                                                   {"type": "tool_use", "id": b["id"], "name": b["name"], "input": {}}}))
            out.append(sse("content_block_delta", {"type": "content_block_delta", "index": i, "delta":
                                                   {"type": "input_json_delta", "partial_json": json.dumps(b["input"])}}))
        out.append(sse("content_block_stop", {"type": "content_block_stop", "index": i}))
    out.append(sse("message_delta", {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None},
                                     "usage": {"output_tokens": out_tok}}))
    out.append(sse("message_stop", {"type": "message_stop"}))
    return "text/event-stream", out


def openai_response(body, raw_len):
    step, names = openai_step(body)
    calls = step_calls(step, names)
    in_tok, out_tok = max(raw_len // 4, 1), 12 + 8 * step
    usage = {"prompt_tokens": in_tok, "completion_tokens": out_tok, "total_tokens": in_tok + out_tok,
             "prompt_tokens_details": {"cached_tokens": 0}, "completion_tokens_details": {"reasoning_tokens": 0}}
    tool_calls = [{"id": f"call_fake_{step}_{i}", "type": "function",
                   "function": {"name": n, "arguments": json.dumps(a)}} for i, (n, a) in enumerate(calls or [])]
    finish = "tool_calls" if calls else "stop"
    base = {"id": f"chatcmpl-fake-{step}", "object": "chat.completion", "model": body.get("model")}
    if not body.get("stream"):
        message = {"role": "assistant", "content": None if calls else ANSWER}
        if tool_calls:
            message["tool_calls"] = tool_calls
        return "application/json", [json.dumps(dict(base, choices=[{"index": 0, "message": message,
                                                                     "finish_reason": finish}], usage=usage)).encode()]
    chunk = dict(base, object="chat.completion.chunk")
    out = [sse(None, dict(chunk, choices=[{"index": 0, "delta": {"role": "assistant"}, "finish_reason": None}]))]
    if tool_calls:
        for i, tc in enumerate(tool_calls):
            out.append(sse(None, dict(chunk, choices=[{"index": 0, "delta": {"tool_calls": [dict(tc, index=i)]},
                                                       "finish_reason": None}])))
    else:
        out.append(sse(None, dict(chunk, choices=[{"index": 0, "delta": {"content": ANSWER}, "finish_reason": None}])))
    out.append(sse(None, dict(chunk, choices=[{"index": 0, "delta": {}, "finish_reason": finish}])))
    if (body.get("stream_options") or {}).get("include_usage"):
        out.append(sse(None, dict(chunk, choices=[], usage=usage)))
    out.append(b"data: [DONE]\n\n")
    return "text/event-stream", out


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        try:
            body = json.loads(raw or b"{}")
        except ValueError:
            body = {}
        path = self.path.split("?")[0]
        if path.endswith("/messages"):
            ctype, parts = anthropic_response(body, len(raw))
        elif path.endswith("/chat/completions"):
            ctype, parts = openai_response(body, len(raw))
        else:
            self.send_error(404)
            return
        self.server.requests.append({"path": path, "model": body.get("model"), "stream": bool(body.get("stream"))})
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.end_headers()
        for p in parts:
            self.wfile.write(p)
            self.wfile.flush()


def serve(port=0):
    """Starts the stub on a background thread; returns (server, url)."""
    srv = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    srv.requests = []
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_address[1]}"


def main():
    parser = argparse.ArgumentParser(description="Scripted fake provider (Anthropic and OpenAI shapes).")
    parser.add_argument("--port", type=int, default=0)
    parser.add_argument("--ready-file")
    args = parser.parse_args()
    srv, url = serve(args.port)
    line = json.dumps({"url": url})
    print(line, flush=True)
    if args.ready_file:
        with open(args.ready_file, "w") as f:
            f.write(line + "\n")
    try:
        threading.Event().wait()
    except KeyboardInterrupt:
        pass
    finally:
        srv.shutdown()
    return 0


if __name__ == "__main__":
    sys.exit(main())
