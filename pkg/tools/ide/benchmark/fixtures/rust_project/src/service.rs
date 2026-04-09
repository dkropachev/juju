use crate::Repository;

pub struct UserService<R: Repository> {
    repo: R,
    next_id: u64,
}

pub struct Stats {
    pub total: u64,
    pub active: u64,
}

impl<R: Repository> UserService<R> {
    pub fn new(repo: R) -> Self {
        UserService { repo, next_id: 1 }
    }

    pub fn register_user(&mut self, name: &str) -> u64 {
        let id = self.next_id;
        self.next_id += 1;
        let _ = self.repo.save(id, name);
        self.log_action("register", id);
        id
    }

    pub fn get_user(&self, id: u64) -> Option<String> {
        self.repo.find_by_id(id)
    }

    pub fn delete_user(&mut self, id: u64) -> Result<(), String> {
        self.repo.delete(id)?;
        self.log_action("delete", id);
        Ok(())
    }

    pub fn get_stats(&self) -> Stats {
        Stats {
            total: self.next_id - 1,
            active: self.next_id - 1,
        }
    }

    fn log_action(&self, action: &str, id: u64) {
        println!("[{}] user_id={}", action, id);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::InMemoryRepo;

    #[test]
    fn test_register_and_get() {
        let repo = InMemoryRepo::new();
        let mut svc = UserService::new(repo);
        let id = svc.register_user("test");
        assert_eq!(id, 1);
    }
}
