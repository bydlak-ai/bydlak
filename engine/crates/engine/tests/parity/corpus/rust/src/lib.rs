//! A tiny arithmetic expression language used for pricing rules.

pub mod eval;
pub mod tokenizer;

pub use eval::evaluate;
pub use tokenizer::{tokenize, Token};
