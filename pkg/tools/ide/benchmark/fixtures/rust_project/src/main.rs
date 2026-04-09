// A small but realistic Rust project for benchmarking the investigate tool.
// Has traits, implementations, method chains, and cross-module references.

mod storage;
mod service;

pub trait Repository {
    fn find_by_id(&self, id: u64) -> Option<String>;
    fn save(&self, id: u64, data: &str) -> Result<(), String>;
    fn delete(&self, id: u64) -> Result<(), String>;
}

pub struct InMemoryRepo {
    data: std::collections::HashMap<u64, String>,
}

impl InMemoryRepo {
    pub fn new() -> Self {
        InMemoryRepo {
            data: std::collections::HashMap::new(),
        }
    }
}

impl Repository for InMemoryRepo {
    fn find_by_id(&self, id: u64) -> Option<String> {
        self.data.get(&id).cloned()
    }

    fn save(&self, _id: u64, _data: &str) -> Result<(), String> {
        Ok(())
    }

    fn delete(&self, _id: u64) -> Result<(), String> {
        Ok(())
    }
}

pub fn create_service() -> service::UserService<InMemoryRepo> {
    let repo = InMemoryRepo::new();
    service::UserService::new(repo)
}

fn main() {
    let mut svc = create_service();
    svc.register_user("alice");
    svc.register_user("bob");
    if let Some(user) = svc.get_user(1) {
        println!("Found user: {}", user);
    }
    let stats = svc.get_stats();
    println!("Total users: {}", stats.total);
}
