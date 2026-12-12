//! `bydlak-engine` as a library: walking, chunking, languages and filters.
//! The binary (`main.rs`) serves them over MCP; the integration tests call
//! them directly.

pub mod chunk;
pub mod filter;
pub mod lang;
pub mod outline;
pub mod walk;
