"""Usage parsing and cost for the metering proxy (KTD24). Stdlib only.

Usage is normalized to one shape for both providers:

    {"input_tokens": uncached prompt tokens,
     "cache_read_tokens": prompt tokens served from the provider cache,
     "cache_write_tokens": prompt tokens written to the cache (Anthropic),
     "output_tokens": completion tokens, reasoning included,
     "reasoning_tokens": the reasoning part of output_tokens, when reported}

- **Anthropic** (Messages API): ``usage.input_tokens`` already excludes the
  cache; ``cache_creation_input_tokens`` and ``cache_read_input_tokens`` are
  separate. In a stream, ``message_start`` carries the input side and
  ``message_delta`` the cumulative ``output_tokens`` (a later value replaces
  an earlier one; it is not added).
- **OpenAI** (Chat Completions, and the Responses API's equivalent
  ``input_tokens``/``output_tokens`` shape, streamed in ``response.completed``): ``prompt_tokens`` includes
  ``prompt_tokens_details.cached_tokens``; ``completion_tokens`` includes
  ``completion_tokens_details.reasoning_tokens``. In a stream, usage arrives
  in the last chunk only when the request set
  ``stream_options.include_usage``; the proxy makes sure it does.

Cost comes from a pinned price table (``prices.json``): USD per million
tokens for ``input``, ``output``, ``cache_read`` and ``cache_write``.
"""

import json

FIELDS = ("input_tokens", "cache_read_tokens", "cache_write_tokens", "output_tokens", "reasoning_tokens")


def empty():
    return {k: 0 for k in FIELDS}


def add(total, usage):
    for k in FIELDS:
        total[k] = total.get(k, 0) + int(usage.get(k) or 0)
    return total


def _int(v):
    return int(v) if isinstance(v, (int, float)) else 0


def from_anthropic(u, into=None):
    """Merges an Anthropic usage object into ``into`` (later values win)."""
    out = into if into is not None else empty()
    if "input_tokens" in u and u["input_tokens"] is not None:
        out["input_tokens"] = _int(u["input_tokens"])
    if u.get("cache_read_input_tokens") is not None:
        out["cache_read_tokens"] = _int(u["cache_read_input_tokens"])
    if u.get("cache_creation_input_tokens") is not None:
        out["cache_write_tokens"] = _int(u["cache_creation_input_tokens"])
    if u.get("output_tokens") is not None:
        out["output_tokens"] = _int(u["output_tokens"])
    return out


def from_openai(u):
    """Chat Completions usage, or Responses API usage (``input_tokens``,
    ``input_tokens_details.cached_tokens``, ``output_tokens``,
    ``output_tokens_details.reasoning_tokens``)."""
    out = empty()
    if "prompt_tokens" not in u and "input_tokens" in u:
        cached = _int((u.get("input_tokens_details") or {}).get("cached_tokens"))
        out["cache_read_tokens"] = cached
        out["input_tokens"] = max(_int(u.get("input_tokens")) - cached, 0)
        out["output_tokens"] = _int(u.get("output_tokens"))
        out["reasoning_tokens"] = _int((u.get("output_tokens_details") or {}).get("reasoning_tokens"))
        return out
    cached = _int((u.get("prompt_tokens_details") or {}).get("cached_tokens"))
    out["cache_read_tokens"] = cached
    out["input_tokens"] = max(_int(u.get("prompt_tokens")) - cached, 0)
    out["output_tokens"] = _int(u.get("completion_tokens"))
    out["reasoning_tokens"] = _int((u.get("completion_tokens_details") or {}).get("reasoning_tokens"))
    return out


def from_json_body(provider, body):
    """Usage of a non-streamed response body (bytes), or None."""
    try:
        data = json.loads(body)
    except ValueError:
        return None
    u = data.get("usage") if isinstance(data, dict) else None
    if not isinstance(u, dict):
        return None
    return from_anthropic(u) if provider == "anthropic" else from_openai(u)


class StreamUsage:
    """Collects usage from an SSE stream, one line at a time."""

    def __init__(self, provider):
        self.provider = provider
        self.usage = None
        self.model = None

    def feed_line(self, line):
        if isinstance(line, bytes):
            line = line.decode("utf-8", "replace")
        line = line.strip()
        if not line.startswith("data:"):
            return
        payload = line[5:].strip()
        if not payload or payload == "[DONE]":
            return
        try:
            data = json.loads(payload)
        except ValueError:
            return
        if not isinstance(data, dict):
            return
        if self.provider == "anthropic":
            kind = data.get("type")
            if kind == "message_start":
                msg = data.get("message") or {}
                self.model = msg.get("model") or self.model
                if isinstance(msg.get("usage"), dict):
                    self.usage = from_anthropic(msg["usage"], self.usage)
            elif kind == "message_delta" and isinstance(data.get("usage"), dict):
                self.usage = from_anthropic(data["usage"], self.usage)
        else:
            resp = data.get("response") if isinstance(data.get("response"), dict) else {}
            self.model = data.get("model") or resp.get("model") or self.model
            if isinstance(data.get("usage"), dict):
                self.usage = from_openai(data["usage"])
            elif isinstance(resp.get("usage"), dict):  # Responses API: response.completed
                self.usage = from_openai(resp["usage"])

    def feed(self, text):
        for line in text.splitlines():
            self.feed_line(line)
        return self


def load_prices(path):
    with open(path, encoding="utf-8") as f:
        table = json.load(f)
    for key, p in table.get("models", {}).items():
        for field in ("input", "output"):
            if not isinstance(p.get(field), (int, float)):
                raise ValueError(f"price table: {key} lacks {field}")
    return table


def price_for(table, provider, model):
    """The price entry for ``provider/model``, or None when not pinned."""
    if not model:
        return None
    return table.get("models", {}).get(f"{provider}/{model}")


def cost_usd(usage, price):
    """USD for one response: per-million-token prices times token counts.
    Cache reads and writes fall back to the input price when not listed."""
    per = 1_000_000
    inp = price["input"]
    return (usage.get("input_tokens", 0) * inp
            + usage.get("cache_read_tokens", 0) * price.get("cache_read", inp)
            + usage.get("cache_write_tokens", 0) * price.get("cache_write", inp)
            + usage.get("output_tokens", 0) * price["output"]) / per
