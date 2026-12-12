//! MCP over stdio: newline-delimited JSON-RPC 2.0 frames.
//!
//! The wire shapes mirror Bydlak's Go client and server in `internal/mcp`, so
//! the Go side talks to the engine with no special cases. On top of the MCP
//! tool surface (`initialize`, `tools/list`, `tools/call`) the engine answers
//! a few versioned Bydlak lifecycle methods (`bydlak/hello`, `bydlak/status`,
//! `bydlak/changed`, `bydlak/shutdown`).

use std::fs;
use std::path::Path;

use bydlak_engine::outline::{self, Symbol};
use bydlak_engine::{filter, lang};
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

/// Handles one request and returns its response frame.
pub fn handle(id: Value, method: &str, params: &Value) -> (Value, After) {
    let result = match method {
        "initialize" => Ok(json!({
            "protocolVersion": MCP_PROTOCOL_VERSION,
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "bydlak-engine", "version": ENGINE_VERSION},
        })),
        "tools/list" => Ok(json!({ "tools": tools() })),
        "tools/call" => call_tool(params),
        "bydlak/hello" => Ok(json!({
            "protocol": ENGINE_PROTOCOL,
            "engine_version": ENGINE_VERSION,
            "capabilities": CAPABILITIES,
        })),
        "bydlak/status" => Ok(json!({"state": "ready", "files": 0, "chunks": 0})),
        "bydlak/changed" => changed(params),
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

fn call_tool(params: &Value) -> Result<Value, (i64, String)> {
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
    match call.name.as_str() {
        "outline" => Ok(outline_tool(arg("path").unwrap_or_default())),
        "find_symbol" => Ok(find_symbol_tool(
            arg("name").unwrap_or_default(),
            arg("path"),
        )),
        _ => Ok(tool_text("No matches.", false)),
    }
}

/// Reads and parses one file for `outline` or `find_symbol`. Directories
/// need the index, which U9 builds.
fn file_symbols(path: &str) -> Result<Vec<Symbol>, Value> {
    let p = Path::new(path);
    if p.is_dir() {
        return Err(tool_text(
            &format!(
                "{path}: is a directory; directory lookups need the index, which is not built yet."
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

fn outline_tool(path: &str) -> Value {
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

fn find_symbol_tool(name: &str, path: Option<&str>) -> Value {
    let Some(path) = path else {
        return tool_text("No matches: the index is not built yet.", false);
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

fn changed(params: &Value) -> Result<Value, (i64, String)> {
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
        assert!(changed(&json!({"paths": ["a.rs"]})).is_ok());
        assert!(changed(&json!({"rescan": true})).is_ok());
        assert_eq!(changed(&json!({})).unwrap_err().0, INVALID_PARAMS);
        assert_eq!(changed(&Value::Null).unwrap_err().0, INVALID_PARAMS);
    }

    #[test]
    fn tool_call_missing_argument_is_tool_error() {
        let r = call_tool(&json!({"name": "outline", "arguments": {}})).unwrap();
        assert_eq!(r["isError"], true);
        let r = call_tool(&json!({"name": "search_code", "arguments": {"query": "x"}})).unwrap();
        assert!(r.get("isError").is_none());
        assert_eq!(r["content"][0]["type"], "text");
    }

    #[test]
    fn unknown_tool_is_invalid_params() {
        let e = call_tool(&json!({"name": "nope"})).unwrap_err();
        assert_eq!(e.0, INVALID_PARAMS);
    }
}
