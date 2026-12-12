//! MCP over stdio: newline-delimited JSON-RPC 2.0 frames.
//!
//! The wire shapes mirror Bydlak's Go client and server in `internal/mcp`, so
//! the Go side talks to the engine with no special cases. On top of the MCP
//! tool surface (`initialize`, `tools/list`, `tools/call`) the engine answers
//! a few versioned Bydlak lifecycle methods (`bydlak/hello`, `bydlak/status`,
//! `bydlak/changed`, `bydlak/shutdown`).

use std::fs;
use std::path::Path;
use std::sync::Arc;

use bydlak_engine::engine::Engine;
use bydlak_engine::outline::{self, Symbol};
use bydlak_engine::{filter, lang, render};
use serde::Deserialize;
use serde_json::{Value, json};

/// MCP protocol revision, the same string `internal/mcp` sends and answers.
pub const MCP_PROTOCOL_VERSION: &str = "2024-11-05";

/// Version of the Bydlak lifecycle protocol. Bydlak refuses an engine whose
/// `bydlak/hello` reports a different number.
pub const ENGINE_PROTOCOL: u32 = 1;

pub const ENGINE_VERSION: &str = env!("CARGO_PKG_VERSION");

pub const PARSE_ERROR: i64 = -32700;
pub const INVALID_REQUEST: i64 = -32600;
pub const METHOD_NOT_FOUND: i64 = -32601;
pub const INVALID_PARAMS: i64 = -32602;

/// Capabilities reported by `bydlak/hello`.
pub const CAPABILITIES: &[&str] = &[
    "search_code",
    "outline",
    "find_symbol",
    "status",
    "changed",
    "shutdown",
];

/// One decoded inbound frame.
#[derive(Debug)]
pub enum Frame {
    /// A request: it carries an id and must get exactly one response.
    Request {
        id: Value,
        method: String,
        params: Value,
    },
    /// A notification: no id, never answered.
    Notification { method: String },
    /// A frame that cannot be served; the value is the error response to send,
    /// or `None` when the frame was a notification and gets no reply.
    Invalid(Option<Value>),
}

/// Decodes one line. Malformed JSON yields a parse error with a null id.
pub fn decode(line: &str) -> Frame {
    let v: Value = match serde_json::from_str(line) {
        Ok(v) => v,
        Err(e) => {
            return Frame::Invalid(Some(error(
                Value::Null,
                PARSE_ERROR,
                &format!("parse error: {e}"),
            )));
        }
    };
    let Value::Object(mut obj) = v else {
        return Frame::Invalid(Some(error(
            Value::Null,
            INVALID_REQUEST,
            "invalid request: frame is not an object",
        )));
    };
    let id = obj.remove("id");
    let method = match obj.remove("method") {
        Some(Value::String(m)) => m,
        _ => {
            return Frame::Invalid(
                id.map(|id| error(id, INVALID_REQUEST, "invalid request: missing method")),
            );
        }
    };
    let params = obj.remove("params").unwrap_or(Value::Null);
    match id {
        Some(id) => Frame::Request { id, method, params },
        None => Frame::Notification { method },
    }
}

/// What the caller must do after sending a response.
#[derive(Debug, PartialEq, Eq)]
pub enum After {
    Continue,
    Exit,
}

/// What requests are served against: the workspace's engine, or none when
/// the engine was started without `--root`.
#[derive(Default)]
pub struct Server {
    pub engine: Option<Arc<Engine>>,
}

/// Handles one request and returns its response frame.
pub fn handle(srv: &Server, id: Value, method: &str, params: &Value) -> (Value, After) {
    let result = match method {
        "initialize" => Ok(json!({
            "protocolVersion": MCP_PROTOCOL_VERSION,
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "bydlak-engine", "version": ENGINE_VERSION},
        })),
        "tools/list" => Ok(json!({ "tools": tools() })),
        "tools/call" => call_tool(srv, params),
        "bydlak/hello" => Ok(json!({
            "protocol": ENGINE_PROTOCOL,
            "engine_version": ENGINE_VERSION,
            "capabilities": CAPABILITIES,
        })),
        "bydlak/status" => Ok(match &srv.engine {
            Some(e) => e.status(),
            None => json!({"state": "ready", "files": 0, "chunks": 0, "cache": "off"}),
        }),
        "bydlak/changed" => changed(srv, params),
        "bydlak/shutdown" => return (response(id, json!({})), After::Exit),
        _ => Err((METHOD_NOT_FOUND, format!("method not found: {method}"))),
    };
    let frame = match result {
        Ok(r) => response(id, r),
        Err((code, msg)) => error(id, code, &msg),
    };
    (frame, After::Continue)
}

pub fn response(id: Value, result: Value) -> Value {
    json!({"jsonrpc": "2.0", "id": id, "result": result})
}

pub fn error(id: Value, code: i64, message: &str) -> Value {
    json!({"jsonrpc": "2.0", "id": id, "error": {"code": code, "message": message}})
}

fn tools() -> Value {
    json!([
        {
            "name": "search_code",
            "description": "Search the workspace's code by meaning and by keywords. Returns the best matching code chunks with file paths and line ranges.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "query": {"type": "string", "description": "What to look for, in words or code."},
                    "path": {"type": "string", "description": "Limit the search to this file or directory."},
                    "budget": {"type": "integer", "minimum": 1, "description": "Approximate token budget for the results."}
                },
                "required": ["query"]
            }
        },
        {
            "name": "outline",
            "description": "List the symbols (functions, types, methods) defined in a file or directory, with line numbers.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "path": {"type": "string", "description": "File or directory to outline."}
                },
                "required": ["path"]
            }
        },
        {
            "name": "find_symbol",
            "description": "Find where a symbol is defined, by name.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "name": {"type": "string", "description": "Symbol name to look up."},
                    "path": {"type": "string", "description": "Limit the lookup to this file or directory."}
                },
                "required": ["name"]
            }
        }
    ])
}

#[derive(Deserialize)]
struct ToolCall {
    name: String,
    #[serde(default)]
    arguments: Value,
}

fn call_tool(srv: &Server, params: &Value) -> Result<Value, (i64, String)> {
    let call: ToolCall = serde_json::from_value(params.clone())
        .map_err(|e| (INVALID_PARAMS, format!("invalid tools/call params: {e}")))?;
    let required = match call.name.as_str() {
        "search_code" => "query",
        "outline" => "path",
        "find_symbol" => "name",
        other => return Err((INVALID_PARAMS, format!("unknown tool: {other}"))),
    };
    if !call.arguments.get(required).is_some_and(Value::is_string) {
        return Ok(tool_text(
            &format!(
                "{}: missing required string argument \"{required}\"",
                call.name
            ),
            true,
        ));
    }
    let arg = |k: &str| call.arguments.get(k).and_then(Value::as_str);
    let engine = srv.engine.as_deref();
    match call.name.as_str() {
        "outline" => Ok(outline_tool(engine, arg("path").unwrap_or_default())),
        "find_symbol" => Ok(find_symbol_tool(
            engine,
            arg("name").unwrap_or_default(),
            arg("path"),
        )),
        _ => Ok(search_tool(
            engine,
            arg("query").unwrap_or_default(),
            arg("path"),
            call.arguments.get("budget").and_then(Value::as_i64),
        )),
    }
}

/// `search_code`: the text goes to the model; the per-hit score breakdown
/// goes in `_meta`, for the UI only (KTD13).
fn search_tool(
    engine: Option<&Engine>,
    query: &str,
    path: Option<&str>,
    budget: Option<i64>,
) -> Value {
    let Some(e) = engine else {
        return tool_text(render::NO_WORKSPACE, false);
    };
    let (text, meta) = e.search(query, path, budget);
    let mut v = tool_text(&text, false);
    v["_meta"] = json!({ "bydlak/search": meta });
    v
}

/// Resolves a tool's path argument against the index: `Some(rel)` when the
/// index holds that file or anything under that directory.
fn indexed(e: &Engine, path: &str) -> Option<String> {
    let rel = e.relative(path)?;
    let p = e.root().join(&rel);
    if e.has_file(&rel) || p.is_dir() {
        Some(rel)
    } else {
        None
    }
}

/// Reads and parses one file for `outline` or `find_symbol` when the index
/// does not hold it. Directories need the index.
fn file_symbols(path: &str) -> Result<Vec<Symbol>, Value> {
    let p = Path::new(path);
    if p.is_dir() {
        return Err(tool_text(
            &format!(
                "{path}: is a directory; directory lookups need the index, and no workspace is indexed."
            ),
            false,
        ));
    }
    let bytes = fs::read(p).map_err(|e| tool_text(&format!("{path}: {e}"), true))?;
    let name = p.file_name().and_then(|n| n.to_str()).unwrap_or_default();
    let text = filter::check(name, bytes)
        .map_err(|why| tool_text(&format!("{path}: not parsed ({})", why.as_str()), true))?;
    let lang = lang::detect(p, &text);
    if !lang.is_code() {
        return Err(tool_text(
            &format!("{path}: no symbols for {} files.", lang.name()),
            false,
        ));
    }
    Ok(outline::outline(lang, &text))
}

fn symbol_line(path: Option<&str>, s: &Symbol) -> String {
    let at = match path {
        Some(p) => format!("{p}:{}-{}", s.start_line, s.end_line),
        None => format!("{}-{}", s.start_line, s.end_line),
    };
    format!("{at} {} {}", s.kind, s.qualified())
}

fn outline_tool(engine: Option<&Engine>, path: &str) -> Value {
    if let Some(e) = engine
        && let Some(rel) = indexed(e, path)
    {
        return match e.outline(&rel) {
            Some(text) => tool_text(&text, false),
            None => tool_text(&format!("{path}: no indexed files."), false),
        };
    }
    let symbols = match file_symbols(path) {
        Ok(s) => s,
        Err(reply) => return reply,
    };
    if symbols.is_empty() {
        return tool_text(&format!("{path}: no symbols."), false);
    }
    let mut out = format!("{path}\n");
    for s in &symbols {
        out.push_str(&symbol_line(None, s));
        out.push('\n');
    }
    tool_text(out.trim_end(), false)
}

fn find_symbol_tool(engine: Option<&Engine>, name: &str, path: Option<&str>) -> Value {
    if let Some(e) = engine {
        let scope = match path {
            None => Some(None),
            Some(p) => indexed(e, p).map(Some),
        };
        if let Some(scope) = scope {
            let found = e.find_symbol(name, scope.as_deref());
            if found.is_empty() {
                let where_ = path.map_or("the index".to_string(), str::to_string);
                return tool_text(&format!("No definition of {name} in {where_}."), false);
            }
            let total = found.len();
            let mut lines: Vec<String> = found.into_iter().take(render::MAX_LIST_LINES).collect();
            if total > lines.len() {
                lines.push(format!(
                    "… {} more; pass a path to narrow.",
                    total - lines.len()
                ));
            }
            return tool_text(&lines.join("\n"), false);
        }
    }
    let Some(path) = path else {
        return tool_text(render::NO_WORKSPACE, false);
    };
    let symbols = match file_symbols(path) {
        Ok(s) => s,
        Err(reply) => return reply,
    };
    let found = outline::find_symbol(&symbols, name);
    if found.is_empty() {
        return tool_text(&format!("No definition of {name} in {path}."), false);
    }
    let lines: Vec<String> = found.iter().map(|s| symbol_line(Some(path), s)).collect();
    tool_text(&lines.join("\n"), false)
}

fn tool_text(text: &str, is_error: bool) -> Value {
    let mut v = json!({"content": [{"type": "text", "text": text}]});
    if is_error {
        v["isError"] = Value::Bool(true);
    }
    v
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Changed {
    paths: Option<Vec<String>>,
    #[serde(default)]
    rescan: bool,
}

fn changed(srv: &Server, params: &Value) -> Result<Value, (i64, String)> {
    let c: Changed = serde_json::from_value(params.clone()).map_err(|e| {
        (
            INVALID_PARAMS,
            format!("invalid bydlak/changed params: {e}"),
        )
    })?;
    if c.paths.is_none() && !c.rescan {
        return Err((
            INVALID_PARAMS,
            "bydlak/changed needs \"paths\" or \"rescan\": true".to_string(),
        ));
    }
    if let Some(e) = &srv.engine {
        if let Some(paths) = &c.paths {
            e.changed(paths);
        }
        if c.rescan {
            e.request_rescan();
        }
    }
    Ok(json!({}))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn notification_is_not_a_request() {
        assert!(matches!(
            decode(r#"{"jsonrpc":"2.0","method":"notifications/initialized"}"#),
            Frame::Notification { .. }
        ));
    }

    #[test]
    fn non_object_is_invalid_request() {
        let Frame::Invalid(Some(e)) = decode("[1,2]") else {
            panic!("expected an error frame");
        };
        assert_eq!(e["error"]["code"], INVALID_REQUEST);
    }

    #[test]
    fn changed_accepts_paths_or_rescan() {
        let srv = Server::default();
        assert!(changed(&srv, &json!({"paths": ["a.rs"]})).is_ok());
        assert!(changed(&srv, &json!({"rescan": true})).is_ok());
        assert_eq!(changed(&srv, &json!({})).unwrap_err().0, INVALID_PARAMS);
        assert_eq!(changed(&srv, &Value::Null).unwrap_err().0, INVALID_PARAMS);
    }

    #[test]
    fn tool_call_missing_argument_is_tool_error() {
        let srv = Server::default();
        let r = call_tool(&srv, &json!({"name": "outline", "arguments": {}})).unwrap();
        assert_eq!(r["isError"], true);
        let r = call_tool(
            &srv,
            &json!({"name": "search_code", "arguments": {"query": "x"}}),
        )
        .unwrap();
        assert!(r.get("isError").is_none());
        assert_eq!(r["content"][0]["type"], "text");
    }

    #[test]
    fn unknown_tool_is_invalid_params() {
        let e = call_tool(&Server::default(), &json!({"name": "nope"})).unwrap_err();
        assert_eq!(e.0, INVALID_PARAMS);
    }
}
