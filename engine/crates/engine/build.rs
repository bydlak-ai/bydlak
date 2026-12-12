//! Points the crate at the model weights it embeds (KTD3) and fails the build
//! with instructions when they have not been fetched. The weights are pinned
//! in `engine/models.lock` and never committed.

use std::path::PathBuf;

const FILES: &[&str] = &[
    "blink-code-16M-int8/config.json",
    "blink-code-16M-int8/model.safetensors",
    "blink-code-16M-int8/tokenizer.json",
    "shimmer/config.json",
    "shimmer/model.safetensors",
    "shimmer/tokenizer.json",
];

fn main() {
    let manifest = PathBuf::from(std::env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR"));
    let models = manifest.join("../../models");
    println!("cargo:rerun-if-changed=../../models.lock");
    let mut missing = Vec::new();
    for f in FILES {
        let p = models.join(f);
        println!("cargo:rerun-if-changed={}", p.display());
        if !p.is_file() {
            missing.push(*f);
        }
    }
    if !missing.is_empty() {
        panic!(
            "\n\nbydlak-engine embeds model weights that are not in engine/models/: {}.\n\
             Run scripts/fetch-models.sh from the repository root, then build again.\n\n",
            missing.join(", ")
        );
    }
    let models = models.canonicalize().expect("canonicalize engine/models");
    println!("cargo:rustc-env=BYDLAK_MODELS_DIR={}", models.display());
}
