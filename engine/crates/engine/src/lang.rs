//! Language detection and grammars (R9–R11, KTD18).
//!
//! A file's language comes from its name or extension, then from a shebang
//! line. Code languages get a tree-sitter grammar and a tags query for outline
//! and symbols; config formats get a grammar or a rule-based splitter; every
//! other text file is plain text.

use std::path::Path;

use tree_sitter::Language;

/// What the engine knows how to parse.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum Lang {
    // Full support (R9): outline, symbols, structure-aware chunks.
    TypeScript,
    Tsx,
    JavaScript,
    Python,
    Java,
    Cpp,
    CSharp,
    Go,
    Rust,
    // Config and infra (R10): labelled chunks.
    Json,
    Yaml,
    Toml,
    Html,
    Css,
    Hcl,
    Markdown,
    Dockerfile,
    Proto,
    GraphQl,
    Make,
    CMake,
    // Everything else (R11): line chunks.
    Text,
}

impl Lang {
    /// The name reported in results.
    pub fn name(self) -> &'static str {
        match self {
            Lang::TypeScript => "typescript",
            Lang::Tsx => "tsx",
            Lang::JavaScript => "javascript",
            Lang::Python => "python",
            Lang::Java => "java",
            Lang::Cpp => "cpp",
            Lang::CSharp => "csharp",
            Lang::Go => "go",
            Lang::Rust => "rust",
            Lang::Json => "json",
            Lang::Yaml => "yaml",
            Lang::Toml => "toml",
            Lang::Html => "html",
            Lang::Css => "css",
            Lang::Hcl => "hcl",
            Lang::Markdown => "markdown",
            Lang::Dockerfile => "dockerfile",
            Lang::Proto => "proto",
            Lang::GraphQl => "graphql",
            Lang::Make => "make",
            Lang::CMake => "cmake",
            Lang::Text => "text",
        }
    }

    /// Reports whether the language has outline and symbol support (R9).
    pub fn is_code(self) -> bool {
        matches!(
            self,
            Lang::TypeScript
                | Lang::Tsx
                | Lang::JavaScript
                | Lang::Python
                | Lang::Java
                | Lang::Cpp
                | Lang::CSharp
                | Lang::Go
                | Lang::Rust
        )
    }

    /// The tree-sitter grammar, or `None` for formats chunked without one.
    pub fn grammar(self) -> Option<Language> {
        let f = match self {
            Lang::TypeScript => tree_sitter_typescript::LANGUAGE_TYPESCRIPT,
            Lang::Tsx => tree_sitter_typescript::LANGUAGE_TSX,
            Lang::JavaScript => tree_sitter_javascript::LANGUAGE,
            Lang::Python => tree_sitter_python::LANGUAGE,
            Lang::Java => tree_sitter_java::LANGUAGE,
            Lang::Cpp => tree_sitter_cpp::LANGUAGE,
            Lang::CSharp => tree_sitter_c_sharp::LANGUAGE,
            Lang::Go => tree_sitter_go::LANGUAGE,
            Lang::Rust => tree_sitter_rust::LANGUAGE,
            Lang::Json => tree_sitter_json::LANGUAGE,
            Lang::Yaml => tree_sitter_yaml::LANGUAGE,
            Lang::Toml => tree_sitter_toml_ng::LANGUAGE,
            Lang::Html => tree_sitter_html::LANGUAGE,
            Lang::Css => tree_sitter_css::LANGUAGE,
            Lang::Hcl => tree_sitter_hcl::LANGUAGE,
            Lang::Markdown => tree_sitter_md::LANGUAGE,
            Lang::Proto => tree_sitter_proto::LANGUAGE,
            Lang::GraphQl => tree_sitter_graphql::LANGUAGE,
            Lang::Make => tree_sitter_make::LANGUAGE,
            Lang::CMake => tree_sitter_cmake::LANGUAGE,
            Lang::Dockerfile | Lang::Text => return None,
        };
        Some(f.into())
    }
}

/// Classifies a file by its name, then by the shebang on its first line.
pub fn detect(path: &Path, head: &str) -> Lang {
    let name = path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or_default();
    if let Some(lang) = by_name(name) {
        return lang;
    }
    by_shebang(head).unwrap_or(Lang::Text)
}

fn by_name(name: &str) -> Option<Lang> {
    let lower = name.to_ascii_lowercase();
    match lower.as_str() {
        "dockerfile" | "containerfile" => return Some(Lang::Dockerfile),
        "makefile" | "gnumakefile" => return Some(Lang::Make),
        "cmakelists.txt" => return Some(Lang::CMake),
        _ => {}
    }
    if lower.starts_with("dockerfile.") || lower.starts_with("containerfile.") {
        return Some(Lang::Dockerfile);
    }
    let ext = lower.rsplit_once('.').map(|(_, e)| e)?;
    Some(match ext {
        "ts" | "mts" | "cts" => Lang::TypeScript,
        "tsx" => Lang::Tsx,
        // The JavaScript grammar parses JSX too.
        "js" | "mjs" | "cjs" | "jsx" => Lang::JavaScript,
        "py" | "pyi" => Lang::Python,
        "java" => Lang::Java,
        // C is plain text (R11); headers are usually shared with C++.
        "cc" | "cpp" | "cxx" | "c++" | "hpp" | "hh" | "hxx" | "h++" | "h" | "ipp" | "tpp" => {
            Lang::Cpp
        }
        "cs" => Lang::CSharp,
        "go" => Lang::Go,
        "rs" => Lang::Rust,
        "json" | "jsonc" | "json5" => Lang::Json,
        "yaml" | "yml" => Lang::Yaml,
        "toml" => Lang::Toml,
        "html" | "htm" | "xhtml" => Lang::Html,
        "css" => Lang::Css,
        "tf" | "hcl" | "tfvars" => Lang::Hcl,
        "md" | "markdown" => Lang::Markdown,
        "dockerfile" | "containerfile" => Lang::Dockerfile,
        "proto" => Lang::Proto,
        "graphql" | "graphqls" | "gql" => Lang::GraphQl,
        "mk" | "mak" => Lang::Make,
        "cmake" => Lang::CMake,
        _ => return None,
    })
}

fn by_shebang(head: &str) -> Option<Lang> {
    let first = head.lines().next()?.strip_prefix("#!")?;
    let mut words = first.split_whitespace();
    let mut prog = words.next()?.rsplit('/').next()?;
    if prog == "env" {
        prog = words.find(|w| !w.starts_with('-'))?;
    }
    if prog.starts_with("python") {
        return Some(Lang::Python);
    }
    match prog {
        "node" | "nodejs" | "deno" | "bun" => Some(Lang::JavaScript),
        "ts-node" | "tsx" => Some(Lang::TypeScript),
        _ => None,
    }
}

/// Every language, in declaration order.
pub const ALL: [Lang; 22] = [
    Lang::TypeScript,
    Lang::Tsx,
    Lang::JavaScript,
    Lang::Python,
    Lang::Java,
    Lang::Cpp,
    Lang::CSharp,
    Lang::Go,
    Lang::Rust,
    Lang::Json,
    Lang::Yaml,
    Lang::Toml,
    Lang::Html,
    Lang::Css,
    Lang::Hcl,
    Lang::Markdown,
    Lang::Dockerfile,
    Lang::Proto,
    Lang::GraphQl,
    Lang::Make,
    Lang::CMake,
    Lang::Text,
];

impl Lang {
    /// The language whose [`Lang::name`] is `name`.
    pub fn from_name(name: &str) -> Option<Lang> {
        ALL.into_iter().find(|l| l.name() == name)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn detects_by_name_extension_and_shebang() {
        assert_eq!(detect(Path::new("a/main.go"), ""), Lang::Go);
        assert_eq!(detect(Path::new("App.TSX"), ""), Lang::Tsx);
        assert_eq!(detect(Path::new("Dockerfile.dev"), ""), Lang::Dockerfile);
        assert_eq!(detect(Path::new("CMakeLists.txt"), ""), Lang::CMake);
        assert_eq!(detect(Path::new("x.php"), "<?php"), Lang::Text);
        assert_eq!(
            detect(Path::new("tool"), "#!/usr/bin/env python3\n"),
            Lang::Python
        );
        assert_eq!(detect(Path::new("run"), "#!/bin/sh\n"), Lang::Text);
    }

    #[test]
    fn every_grammar_loads() {
        let mut parser = tree_sitter::Parser::new();
        for lang in ALL {
            if let Some(g) = lang.grammar() {
                parser
                    .set_language(&g)
                    .unwrap_or_else(|e| panic!("{}: {e}", lang.name()));
            }
        }
    }
}
