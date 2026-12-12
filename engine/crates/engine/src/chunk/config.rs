//! Labelled chunks for config and infra files (R10, KTD18).
//!
//! Each format names its items: key paths for JSON, YAML and TOML
//! (`jobs.build.steps[2]`), blocks for HCL (`resource "aws_s3_bucket"
//! "logs"`), headings for Markdown, selectors for CSS, tags for HTML,
//! definitions for protobuf and GraphQL, targets for Makefiles and commands
//! for CMake. Dockerfiles use a rule-based splitter: the only Dockerfile
//! grammar crate is built for tree-sitter 0.20 and cannot load here.

use tree_sitter::Node;

use super::{Chunk, Kids, LineIndex, Seg, segment, target, to_chunks};
use crate::lang::Lang;
use crate::outline;

/// Chunks a config file, or `None` when `lang` is not a config format or the
/// file does not parse.
pub fn chunk(lang: Lang, src: &str) -> Option<Vec<Chunk>> {
    if lang == Lang::Dockerfile {
        return Some(dockerfile(src));
    }
    let kids: for<'t> fn(Node<'t>, &str, &[u8]) -> Kids<'t> = match lang {
        Lang::Json => json,
        Lang::Yaml => yaml,
        Lang::Toml => toml,
        Lang::Hcl => hcl,
        Lang::Markdown => markdown,
        Lang::Css => css,
        Lang::Html => html,
        Lang::Proto => proto,
        Lang::GraphQl => graphql,
        Lang::Make => make,
        Lang::CMake => cmake,
        _ => return None,
    };
    let tree = outline::parse(lang, src)?;
    let bytes = src.as_bytes();
    let segs = segment(tree.root_node(), "", true, &|n, l| kids(n, l, bytes));
    Some(to_chunks(src, segs))
}

fn text<'a>(node: Node, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or_default()
}

/// Collapses whitespace and shortens a label to at most 80 characters.
fn squash(s: &str) -> String {
    let mut out = s.split_whitespace().collect::<Vec<_>>().join(" ");
    if out.chars().count() > 80 {
        out = out.chars().take(79).collect::<String>() + "…";
    }
    out
}

/// A node's text up to its opening brace, on its first line.
fn header(node: Node, src: &[u8]) -> String {
    let t = text(node, src);
    let line = t.lines().next().unwrap_or_default();
    squash(line.split('{').next().unwrap_or_default())
}

fn unquote(s: &str) -> &str {
    let s = s.trim();
    for q in ['"', '\''] {
        if let Some(inner) = s.strip_prefix(q).and_then(|x| x.strip_suffix(q)) {
            return inner;
        }
    }
    s
}

/// `a.b` for key paths.
fn key(path: &str, k: &str) -> String {
    if path.is_empty() {
        k.to_string()
    } else {
        format!("{path}.{k}")
    }
}

/// `a > b` for nested blocks and headings.
fn nest(path: &str, k: &str) -> String {
    if path.is_empty() {
        k.to_string()
    } else if k.is_empty() {
        path.to_string()
    } else {
        format!("{path} > {k}")
    }
}

fn named<'t>(node: Node<'t>) -> Vec<Node<'t>> {
    let mut c = node.walk();
    node.named_children(&mut c).collect()
}

fn same<'t>(node: Node<'t>, label: &str) -> Kids<'t> {
    Some(
        named(node)
            .into_iter()
            .map(|n| (n, label.to_string()))
            .collect(),
    )
}

fn is_comment(n: Node) -> bool {
    n.kind().contains("comment")
}

/// Array elements labelled `path[i]`, comments keeping the parent's label.
fn indexed<'t>(items: Vec<Node<'t>>, label: &str) -> Kids<'t> {
    let mut i = 0;
    Some(
        items
            .into_iter()
            .map(|n| {
                if is_comment(n) {
                    (n, label.to_string())
                } else {
                    i += 1;
                    (n, format!("{label}[{}]", i - 1))
                }
            })
            .collect(),
    )
}

fn json<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "document" => same(node, label),
        "object" => Some(
            named(node)
                .into_iter()
                .map(|n| {
                    let l = match n.child_by_field_name("key") {
                        Some(k) if n.kind() == "pair" => key(label, unquote(text(k, src))),
                        _ => label.to_string(),
                    };
                    (n, l)
                })
                .collect(),
        ),
        "pair" => node
            .child_by_field_name("value")
            .map(|v| vec![(v, label.to_string())]),
        "array" => indexed(named(node), label),
        _ => None,
    }
}

fn yaml<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "stream" | "document" | "block_node" | "flow_node" | "block_sequence_item" => {
            same(node, label)
        }
        "block_mapping" | "flow_mapping" => Some(
            named(node)
                .into_iter()
                .map(|n| {
                    let l = match n.child_by_field_name("key") {
                        Some(k) => key(label, unquote(text(k, src))),
                        None => label.to_string(),
                    };
                    (n, l)
                })
                .collect(),
        ),
        "block_mapping_pair" | "flow_pair" => node
            .child_by_field_name("value")
            .map(|v| vec![(v, label.to_string())]),
        "block_sequence" | "flow_sequence" => indexed(named(node), label),
        _ => None,
    }
}

fn toml_key(node: Node, src: &[u8]) -> String {
    named(node)
        .into_iter()
        .find(|n| n.kind().ends_with("_key"))
        .map(|k| text(k, src).split_whitespace().collect::<String>())
        .unwrap_or_default()
}

fn toml<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "document" => {
            let mut seen: Vec<(String, usize)> = Vec::new();
            Some(
                named(node)
                    .into_iter()
                    .map(|n| {
                        let l = match n.kind() {
                            "pair" | "table" => key(label, &toml_key(n, src)),
                            "table_array_element" => {
                                let k = toml_key(n, src);
                                let i = match seen.iter_mut().find(|(s, _)| *s == k) {
                                    Some((_, i)) => {
                                        *i += 1;
                                        *i
                                    }
                                    None => {
                                        seen.push((k.clone(), 0));
                                        0
                                    }
                                };
                                format!("{}[{i}]", key(label, &k))
                            }
                            _ => label.to_string(),
                        };
                        (n, l)
                    })
                    .collect(),
            )
        }
        "table" | "table_array_element" => Some(
            named(node)
                .into_iter()
                .filter(|n| !n.kind().ends_with("_key"))
                .map(|n| {
                    let l = if n.kind() == "pair" {
                        key(label, &toml_key(n, src))
                    } else {
                        label.to_string()
                    };
                    (n, l)
                })
                .collect(),
        ),
        _ => None,
    }
}

/// `resource "aws_s3_bucket" "logs"`: a block's type and labels.
fn hcl_block_label(node: Node, src: &[u8]) -> String {
    let parts: Vec<&str> = named(node)
        .into_iter()
        .take_while(|n| n.kind() != "block_start")
        .map(|n| text(n, src))
        .collect();
    squash(&parts.join(" "))
}

fn hcl<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "config_file" => same(node, label),
        "body" => Some(
            named(node)
                .into_iter()
                .map(|n| {
                    let l = match n.kind() {
                        "block" => nest(label, &hcl_block_label(n, src)),
                        "attribute" => named(n)
                            .first()
                            .map_or(label.to_string(), |id| key(label, text(*id, src))),
                        _ => label.to_string(),
                    };
                    (n, l)
                })
                .collect(),
        ),
        "block" => named(node)
            .into_iter()
            .find(|n| n.kind() == "body")
            .map(|b| vec![(b, label.to_string())]),
        _ => None,
    }
}

fn md_heading(section: Node, src: &[u8]) -> String {
    let Some(h) = named(section)
        .into_iter()
        .find(|n| n.kind().ends_with("_heading"))
    else {
        return String::new();
    };
    match named(h)
        .into_iter()
        .find(|n| n.kind() == "inline" || n.kind() == "heading_content")
    {
        Some(i) => squash(text(i, src)),
        None => squash(text(h, src).trim_start_matches('#')),
    }
}

fn markdown<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "document" | "section" => Some(
            named(node)
                .into_iter()
                .map(|n| {
                    let l = if n.kind() == "section" {
                        nest(label, &md_heading(n, src))
                    } else {
                        label.to_string()
                    };
                    (n, l)
                })
                .collect(),
        ),
        _ => None,
    }
}

fn css_items<'t>(container: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    Some(
        named(container)
            .into_iter()
            .map(|n| {
                let l = match n.kind() {
                    "rule_set" => named(n)
                        .into_iter()
                        .find(|s| s.kind() == "selectors")
                        .map_or(label.to_string(), |s| nest(label, &squash(text(s, src)))),
                    k if k.ends_with("_statement") && k != "import_statement" => {
                        nest(label, &header(n, src))
                    }
                    "at_rule" => nest(label, &header(n, src)),
                    _ => label.to_string(),
                };
                (n, l)
            })
            .collect(),
    )
}

fn css<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "stylesheet" => css_items(node, label, src),
        "block" => css_items(node, label, src),
        k if k == "rule_set" || k == "at_rule" || k.ends_with("_statement") => named(node)
            .into_iter()
            .find(|n| n.kind() == "block")
            .map(|b| vec![(b, label.to_string())]),
        _ => None,
    }
}

/// `nav#menu`: an element's tag and id.
fn html_label(node: Node, src: &[u8]) -> String {
    let Some(tag) = named(node)
        .into_iter()
        .find(|n| n.kind() == "start_tag" || n.kind() == "self_closing_tag")
    else {
        return node.kind().trim_end_matches("_element").to_string();
    };
    let mut out = String::new();
    for part in named(tag) {
        match part.kind() {
            "tag_name" => out.push_str(text(part, src)),
            "attribute" => {
                let kids = named(part);
                let is_id = kids
                    .first()
                    .is_some_and(|n| text(*n, src).eq_ignore_ascii_case("id"));
                if let (true, Some(v)) = (is_id, kids.get(1)) {
                    out.push('#');
                    out.push_str(unquote(text(*v, src)));
                }
            }
            _ => {}
        }
    }
    out
}

fn html<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "document" | "fragment" | "element" => Some(
            named(node)
                .into_iter()
                .filter(|n| !n.kind().ends_with("_tag"))
                .map(|n| {
                    let l = if n.kind().ends_with("element") {
                        nest(label, &html_label(n, src))
                    } else {
                        label.to_string()
                    };
                    (n, l)
                })
                .collect(),
        ),
        _ => None,
    }
}

/// `message Item`, `service InventoryService`, `rpc GetItem`.
fn proto_label(node: Node, src: &[u8]) -> Option<String> {
    let kind = node.kind();
    if !matches!(
        kind,
        "message" | "enum" | "service" | "rpc" | "extend" | "oneof"
    ) {
        return None;
    }
    let name = named(node)
        .into_iter()
        .find(|n| n.kind().ends_with("_name") || n.kind() == "identifier")
        .map(|n| text(n, src))
        .unwrap_or_default();
    Some(squash(&format!("{kind} {name}")))
}

fn proto<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    let container = node.kind() == "source_file" || proto_label(node, src).is_some();
    if !container {
        return None;
    }
    let mut items = Vec::new();
    for n in named(node) {
        if n.kind().ends_with("_body") {
            items.extend(named(n));
        } else {
            items.push(n);
        }
    }
    Some(
        items
            .into_iter()
            .map(|n| {
                let l = match proto_label(n, src) {
                    Some(own) => nest(label, &own),
                    None => label.to_string(),
                };
                (n, l)
            })
            .collect(),
    )
}

fn graphql<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "source_file" => same(node, label),
        "document" => Some(
            named(node)
                .into_iter()
                .map(|n| (n, nest(label, &header(n, src))))
                .collect(),
        ),
        _ => None,
    }
}

fn make<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    if node.kind() != "makefile" {
        return None;
    }
    Some(
        named(node)
            .into_iter()
            .map(|n| {
                let l = match named(n).first() {
                    Some(t) if n.kind() == "rule" && t.kind() == "targets" => {
                        let targets = squash(text(*t, src));
                        if targets.starts_with('.') {
                            label.to_string()
                        } else {
                            nest(label, &targets)
                        }
                    }
                    _ => label.to_string(),
                };
                (n, l)
            })
            .collect(),
    )
}

/// `add_executable(server)`, `function(add_test_target)`.
fn cmake_label(node: Node, src: &[u8]) -> String {
    let first_arg = |n: Node| -> String {
        named(n)
            .into_iter()
            .find(|a| a.kind() == "argument_list")
            .and_then(|al| named(al).first().map(|a| squash(text(*a, src))))
            .unwrap_or_default()
    };
    match node.kind() {
        "normal_command" => {
            let name = named(node)
                .first()
                .map(|i| text(*i, src))
                .unwrap_or_default();
            format!("{name}({})", first_arg(node))
        }
        "function_def" | "macro_def" => {
            let cmd = named(node).first().copied();
            let word = node.kind().trim_end_matches("_def");
            format!("{word}({})", cmd.map(first_arg).unwrap_or_default())
        }
        _ => header(node, src),
    }
}

fn cmake<'t>(node: Node<'t>, label: &str, src: &[u8]) -> Kids<'t> {
    match node.kind() {
        "source_file" | "body" => Some(
            named(node)
                .into_iter()
                .map(|n| {
                    let l = if is_comment(n) {
                        label.to_string()
                    } else {
                        nest(label, &cmake_label(n, src))
                    };
                    (n, l)
                })
                .collect(),
        ),
        _ => None,
    }
}

/// Rule-based Dockerfile splitter: one segment per instruction (with its
/// continuation lines and the comments before it), labelled by the build
/// stage's `FROM` line. Instructions merge up to [`target`] bytes within a stage.
fn dockerfile(src: &str) -> Vec<Chunk> {
    let idx = LineIndex::new(src);
    let mut segs: Vec<(Seg, bool)> = Vec::new();
    let mut stage = String::new();
    let mut lead: Option<usize> = None;
    let mut i = 0;
    while i < idx.len() {
        let line = idx.line(i);
        let trimmed = line.trim();
        if trimmed.starts_with('#') {
            lead.get_or_insert(i);
        }
        if trimmed.is_empty() || trimmed.starts_with('#') {
            i += 1;
            continue;
        }
        let first = lead.take().unwrap_or(i);
        let mut last = i;
        while idx.line(last).trim_end().ends_with('\\') && last + 1 < idx.len() {
            last += 1;
        }
        let word = trimmed.split_whitespace().next().unwrap_or_default();
        let is_from = word.eq_ignore_ascii_case("FROM");
        if is_from {
            stage = squash(trimmed);
        }
        let start = idx.start(first);
        let end = idx.start(last) + idx.line(last).len();
        segs.push((Seg::new(start, end, &stage), is_from));
        i = last + 1;
    }
    let mut merged: Vec<Seg> = Vec::new();
    for (seg, is_from) in segs {
        match merged.last_mut() {
            Some(m) if !is_from && seg.end - m.start <= target() => m.absorb(seg),
            _ => merged.push(seg),
        }
    }
    to_chunks(src, merged)
}
