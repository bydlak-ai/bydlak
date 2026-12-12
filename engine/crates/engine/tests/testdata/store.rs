use std::collections::HashMap;

pub struct Store {
    items: HashMap<String, u32>,
}

pub enum Event {
    Added(String),
    Removed(String),
}

pub trait Backend {
    fn save(&self, key: &str) -> bool;
}

impl Store {
    pub fn new() -> Self {
        Store {
            items: HashMap::new(),
        }
    }

    pub fn add(&mut self, name: &str) {
        *self.items.entry(name.to_string()).or_insert(0) += 1;
    }
}

pub fn summarize(store: &Store) -> usize {
    store.items.len()
}
