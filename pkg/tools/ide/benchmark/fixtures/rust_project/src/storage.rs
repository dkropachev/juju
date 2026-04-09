use crate::Repository;
use std::fs;
use std::path::PathBuf;

pub struct FileRepo {
    base_dir: PathBuf,
}

impl FileRepo {
    pub fn new(dir: &str) -> Self {
        FileRepo {
            base_dir: PathBuf::from(dir),
        }
    }

    fn path_for(&self, id: u64) -> PathBuf {
        self.base_dir.join(format!("{}.dat", id))
    }
}

impl Repository for FileRepo {
    fn find_by_id(&self, id: u64) -> Option<String> {
        fs::read_to_string(self.path_for(id)).ok()
    }

    fn save(&self, id: u64, data: &str) -> Result<(), String> {
        fs::write(self.path_for(id), data).map_err(|e| e.to_string())
    }

    fn delete(&self, id: u64) -> Result<(), String> {
        fs::remove_file(self.path_for(id)).map_err(|e| e.to_string())
    }
}
