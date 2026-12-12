//! Outlines and symbol lookup for the full-support languages (R9, KTD18).
//!
//! Each language runs its grammar's own tags query (`queries/tags.scm`, as the
//! crate ships it), plus a few hand-written patterns for definitions that
//! query leaves out. Only `@definition.*` captures count; references are
//! ignored.

use std::cell::RefCell;
use std::collections::HashMap;
use std::sync::OnceLock;

use streaming_iterator::StreamingIterator;
use tree_sitter::{Node, Parser, Query, QueryCursor, Tree};

use crate::lang::Lang;

/// One definition in a file. Lines are 1-based and inclusive.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Symbol {
    pub name: String,
    /// `function`, `method`, `class`, `struct`, `interface`, `type`, …
    pub kind: String,
    /// The qualified name of the enclosing definition, e.g. `Server` for a
    /// method on `Server`.
    pub container: Option<String>,
    pub start_line: usize,
    pub end_line: usize,
    pub start_byte: usize,
    pub end_byte: usize,
}

impl Symbol {
    /// The symbol path, e.g. `Server.Handle`.
    pub fn qualified(&self) -> String {
        match &self.container {
            Some(c) => format!("{c}.{}", self.name),
            None => self.name.clone(),
        }
    }
}

thread_local! {
    static PARSER: RefCell<Parser> = RefCell::new(Parser::new());
}

/// Parses `src` with the language's grammar. `None` when the language has
/// no grammar or parsing fails.
pub fn parse(lang: Lang, src: &str) -> Option<Tree> {
    let grammar = lang.grammar()?;
    PARSER.with(|p| {
        let mut p = p.borrow_mut();
        p.set_language(&grammar).ok()?;
        p.parse(src, None)
    })
}

/// Parses `src` and returns its definitions in source order. Empty for
/// languages without outline support.
pub fn outline(lang: Lang, src: &str) -> Vec<Symbol> {
    match parse(lang, src) {
        Some(tree) if lang.is_code() => outline_tree(lang, &tree, src),
        _ => Vec::new(),
    }
}

/// Returns the definitions named `name` (or whose symbol path is `name`, such
/// as `Server.Handle`).
pub fn find_symbol<'a>(symbols: &'a [Symbol], name: &str) -> Vec<&'a Symbol> {
    symbols
        .iter()
        .filter(|s| s.name == name || s.qualified() == name)
        .collect()
}

/// The tags query for `lang`: the grammar's `tags.scm` plus our additions.
pub fn tags_source(lang: Lang) -> Option<String> {
    let (base, extra): (&[&str], &str) = match lang {
        Lang::TypeScript | Lang::Tsx => (
            &[
                tree_sitter_javascript::TAGS_QUERY,
                tree_sitter_typescript::TAGS_QUERY,
            ],
            r#"
(type_alias_declaration name: (type_identifier) @name) @definition.type
(enum_declaration name: (identifier) @name) @definition.enum
"#,
        ),
        Lang::JavaScript => (&[tree_sitter_javascript::TAGS_QUERY], ""),
        Lang::Python => (&[tree_sitter_python::TAGS_QUERY], ""),
        Lang::Java => (
            &[tree_sitter_java::TAGS_QUERY],
            r#"
(enum_declaration name: (identifier) @name) @definition.enum
(record_declaration name: (identifier) @name) @definition.class
(constructor_declaration name: (identifier) @name) @definition.method
"#,
        ),
        Lang::Cpp => (
            &[tree_sitter_cpp::TAGS_QUERY],
            r#"
(namespace_definition name: (namespace_identifier) @name) @definition.module
"#,
        ),
        Lang::CSharp => (
            &[tree_sitter_c_sharp::TAGS_QUERY],
            r#"
(struct_declaration name: (identifier) @name) @definition.struct
(enum_declaration name: (identifier) @name) @definition.enum
(record_declaration name: (identifier) @name) @definition.class
(constructor_declaration name: (identifier) @name) @definition.method
(property_declaration name: (identifier) @name) @definition.property
(namespace_declaration name: (qualified_name) @name) @definition.module
(file_scoped_namespace_declaration name: (_) @name) @definition.module
"#,
        ),
        Lang::Go => (&[tree_sitter_go::TAGS_QUERY], ""),
        Lang::Rust => (
            &[tree_sitter_rust::TAGS_QUERY],
            r#"
(declaration_list (function_signature_item name: (identifier) @name) @definition.method)
"#,
        ),
        _ => return None,
    };
    let mut s = base.join("\n");
    s.push('\n');
    s.push_str(extra);
    Some(s)
}

/// The compiled tags query for `lang`, built once.
pub fn tags_query(lang: Lang) -> Option<&'static Query> {
    static QUERIES: OnceLock<HashMap<Lang, Query>> = OnceLock::new();
    let all = QUERIES.get_or_init(|| {
        let mut m = HashMap::new();
        for lang in [
            Lang::TypeScript,
            Lang::Tsx,
            Lang::JavaScript,
            Lang::Python,
            Lang::Java,
            Lang::Cpp,
            Lang::CSharp,
            Lang::Go,
            Lang::Rust,
        ] {
            let (Some(src), Some(grammar)) = (tags_source(lang), lang.grammar()) else {
                continue;
            };
            match Query::new(&grammar, &src) {
                Ok(q) => {
                    m.insert(lang, q);
                }
                Err(e) => eprintln!("bydlak-engine: {} tags query: {e}", lang.name()),
            }
        }
        m
    });
    all.get(&lang)
}

/// Extracts definitions from a parsed tree, in source order.
pub fn outline_tree(lang: Lang, tree: &Tree, src: &str) -> Vec<Symbol> {
    let Some(query) = tags_query(lang) else {
        return Vec::new();
    };
    let names = query.capture_names();
    let bytes = src.as_bytes();
    let mut found: Vec<(Symbol, Option<String>)> = Vec::new();
    let mut cursor = QueryCursor::new();
    let mut matches = cursor.matches(query, tree.root_node(), bytes);
    while let Some(m) = matches.next() {
        let mut name = None;
        let mut def = None;
        let mut scope = None;
        for c in m.captures() {
            let cap = names[c.index as usize];
            if cap == "name" {
                name = Some(c.node);
            } else if let Some(kind) = cap.strip_prefix("definition.") {
                def = Some((c.node, kind));
            } else if cap == "local.scope" {
                scope = Some(c.node);
            }
        }
        let (Some(name), Some((node, kind))) = (name, def) else {
            continue;
        };
        let Ok(text) = name.utf8_text(bytes) else {
            continue;
        };
        let node = definition_node(node);
        let explicit = scope
            .and_then(|s| s.utf8_text(bytes).ok())
            .map(str::to_string)
            .or_else(|| explicit_container(lang, node, bytes));
        found.push((
            Symbol {
                name: text.trim().to_string(),
                kind: kind_for(node, kind).to_string(),
                container: None,
                start_line: node.start_position().row + 1,
                end_line: end_row(node) + 1,
                start_byte: node.start_byte(),
                end_byte: node.end_byte(),
            },
            explicit,
        ));
    }
    // One entry per definition: a Rust method matches both the method and
    // the function pattern.
    found.sort_by(|a, b| {
        (a.0.start_byte, std::cmp::Reverse(a.0.end_byte), &a.0.name).cmp(&(
            b.0.start_byte,
            std::cmp::Reverse(b.0.end_byte),
            &b.0.name,
        ))
    });
    found.dedup_by(|b, a| {
        let same = a.0.start_byte == b.0.start_byte
            && a.0.end_byte == b.0.end_byte
            && a.0.name == b.0.name;
        if same && b.0.kind == "method" {
            a.0.kind = "method".to_string();
        }
        same
    });

    // Containers by nesting; the stack holds the open enclosing definitions.
    let mut out: Vec<Symbol> = Vec::with_capacity(found.len());
    let mut stack: Vec<usize> = Vec::new();
    for (mut sym, explicit) in found {
        while let Some(&top) = stack.last() {
            if out[top].end_byte >= sym.end_byte && out[top].start_byte <= sym.start_byte {
                break;
            }
            stack.pop();
        }
        let parent = stack.last().map(|&i| &out[i]);
        if let Some(p) = parent
            && sym.kind == "function"
            && matches!(
                p.kind.as_str(),
                "class" | "struct" | "interface" | "trait" | "enum"
            )
        {
            sym.kind = "method".to_string();
        }
        sym.container = explicit.or_else(|| parent.map(Symbol::qualified));
        out.push(sym);
        stack.push(out.len() - 1);
    }
    out
}

/// The row of a node's last character, so a node ending in a newline does
/// not claim the next line.
fn end_row(node: Node) -> usize {
    let end = node.end_position();
    if end.column == 0 && end.row > node.start_position().row {
        end.row - 1
    } else {
        end.row
    }
}

/// Widens a captured declarator to the whole definition, so a C++ function's
/// range covers its body.
fn definition_node(node: Node) -> Node {
    if node.kind() != "function_declarator" {
        return node;
    }
    let mut cur = node;
    while let Some(p) = cur.parent() {
        match p.kind() {
            "function_definition" | "declaration" | "field_declaration" => {
                return match p.parent() {
                    Some(t) if t.kind() == "template_declaration" => t,
                    _ => p,
                };
            }
            "pointer_declarator" | "reference_declarator" | "function_declarator" => cur = p,
            _ => return node,
        }
    }
    node
}

fn kind_for<'a>(node: Node, kind: &'a str) -> &'a str {
    match node.kind() {
        "struct_item" | "struct_specifier" | "struct_declaration" => "struct",
        "enum_item" | "enum_specifier" | "enum_declaration" => "enum",
        "union_item" => "union",
        "type_item" | "type_spec" | "type_alias_declaration" => "type",
        "trait_item" => "trait",
        "interface_declaration" => "interface",
        _ => kind,
    }
}

/// The container a definition names itself: a Go method's receiver type or
/// the type of the Rust `impl` block a method sits in.
fn explicit_container(lang: Lang, node: Node, src: &[u8]) -> Option<String> {
    match lang {
        Lang::Go if node.kind() == "method_declaration" => {
            let recv = node.child_by_field_name("receiver")?;
            let text = recv.utf8_text(src).ok()?;
            // "(s *Server[T])" -> "Server"
            let inner = text.trim_matches(|c| c == '(' || c == ')');
            let ty = inner.split_whitespace().last()?;
            let ty = ty.trim_start_matches('*');
            let ty = ty.split('[').next()?;
            Some(ty.to_string()).filter(|t| !t.is_empty())
        }
        Lang::Rust => {
            let mut cur = node.parent();
            while let Some(p) = cur {
                match p.kind() {
                    "impl_item" => {
                        let ty = p.child_by_field_name("type")?;
                        let text = ty.utf8_text(src).ok()?;
                        return Some(text.split('<').next()?.trim().to_string());
                    }
                    "declaration_list" => cur = p.parent(),
                    _ => return None,
                }
            }
            None
        }
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_tags_query_compiles() {
        for lang in [
            Lang::TypeScript,
            Lang::Tsx,
            Lang::JavaScript,
            Lang::Python,
            Lang::Java,
            Lang::Cpp,
            Lang::CSharp,
            Lang::Go,
            Lang::Rust,
        ] {
            let src = tags_source(lang).unwrap();
            if let Err(e) = Query::new(&lang.grammar().unwrap(), &src) {
                panic!("{}: {e}", lang.name());
            }
        }
    }

    #[test]
    fn go_method_has_receiver_container() {
        let src = "package p\n\ntype Server struct{}\n\nfunc (s *Server) Handle() {\n}\n";
        let syms = outline(Lang::Go, src);
        let m = syms.iter().find(|s| s.name == "Handle").unwrap();
        assert_eq!(m.kind, "method");
        assert_eq!(m.qualified(), "Server.Handle");
        assert_eq!((m.start_line, m.end_line), (5, 6));
    }
}
