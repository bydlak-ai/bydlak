//! `bydlak-engine` as a library: walking, chunking, languages, filters, the
//! index and its retrieval pipeline. The binary (`main.rs`) serves them over
//! MCP; the integration tests call them directly.

pub mod cache;
pub mod chunk;
pub mod crash;
pub mod embed;
pub mod engine;
pub mod filter;
pub mod fresh;
pub mod index;
pub mod lang;
pub mod lexical;
pub mod outline;
pub mod rank;
pub mod render;
pub mod walk;
