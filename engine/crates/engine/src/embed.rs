//! Static-embedding models, embedded in the binary (R2, KTD3, KTD17).
//!
//! The dense model is minishlab/blink-code-16M-int8 and the sparse lexical
//! model is minishlab/shimmer, both MIT-licensed by Minish and pinned in
//! `engine/models.lock`. Their bytes are compiled in with `include_bytes!`
//! and loaded from memory by `model2vec-rs`, so nothing is read from disk or
//! the network at runtime. Each model is loaded once, on first use.

use std::sync::OnceLock;

use model2vec_rs::model::StaticModel;
use model2vec_rs::sparse::SparseStaticModel;

macro_rules! model_file {
    ($dir:literal, $file:literal) => {
        include_bytes!(concat!(env!("BYDLAK_MODELS_DIR"), "/", $dir, "/", $file))
    };
}

static DENSE_TOKENIZER: &[u8] = model_file!("blink-code-16M-int8", "tokenizer.json");
static DENSE_WEIGHTS: &[u8] = model_file!("blink-code-16M-int8", "model.safetensors");
static DENSE_CONFIG: &[u8] = model_file!("blink-code-16M-int8", "config.json");
static SPARSE_TOKENIZER: &[u8] = model_file!("shimmer", "tokenizer.json");
static SPARSE_WEIGHTS: &[u8] = model_file!("shimmer", "model.safetensors");
static SPARSE_CONFIG: &[u8] = model_file!("shimmer", "config.json");

/// Identifies the embedded dense model in the disk cache: a cache built with
/// other weights is discarded.
pub const DENSE_MODEL_ID: &str =
    "minishlab/blink-code-16M-int8@fab6ed20c9564d7c2b285cabcb977b21544bcd2c";

/// How many texts are embedded per model call.
pub const BATCH: usize = 256;

static DENSE: OnceLock<StaticModel> = OnceLock::new();
static SPARSE: OnceLock<SparseStaticModel> = OnceLock::new();

/// The dense model. Panics only if the embedded bytes are corrupt, which the
/// build's checksums rule out.
pub fn dense() -> &'static StaticModel {
    DENSE.get_or_init(|| {
        StaticModel::from_bytes(DENSE_TOKENIZER, DENSE_WEIGHTS, DENSE_CONFIG, None)
            .expect("embedded blink-code-16M-int8 weights load")
    })
}

/// The Shimmer sparse model.
pub fn sparse() -> &'static SparseStaticModel {
    SPARSE.get_or_init(|| {
        SparseStaticModel::from_bytes(SPARSE_TOKENIZER, SPARSE_WEIGHTS, SPARSE_CONFIG)
            .expect("embedded shimmer weights load")
    })
}

/// The dense embedding width.
pub fn dim() -> usize {
    dense().dim()
}

/// Embeds documents, unit-normalized, without truncation (as Semble does).
pub fn embed_documents(texts: &[String]) -> Vec<Vec<f32>> {
    dense().encode_with_args(texts, None, BATCH, None)
}

/// Embeds a query with the model's own length limit (as Semble does).
pub fn embed_query(query: &str) -> Vec<f32> {
    dense().encode_single(query)
}

/// Cosine similarity of two unit vectors.
pub fn dot(a: &[f32], b: &[f32]) -> f32 {
    a.iter().zip(b).map(|(x, y)| x * y).sum()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn models_load_from_embedded_bytes() {
        assert_eq!(dim(), 256);
        let v = embed_query("parse the config file");
        let norm: f32 = v.iter().map(|x| x * x).sum::<f32>().sqrt();
        assert!((norm - 1.0).abs() < 1e-3, "norm {norm}");
        let docs = embed_documents(&["fn parse_config() {}".into(), "chocolate cake".into()]);
        assert!(dot(&v, &docs[0]) > dot(&v, &docs[1]));
        assert!(sparse().dim() > 1000);
    }
}
