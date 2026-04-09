import { Repository } from './repository';

export interface Stats {
    total: number;
    active: number;
}

export class UserService {
    private repo: Repository;
    private nextId: number = 1;

    constructor(repo: Repository) {
        this.repo = repo;
    }

    registerUser(name: string): number {
        const id = this.nextId++;
        this.repo.save(id, name);
        this.logAction('register', id);
        return id;
    }

    getUser(id: number): string | undefined {
        return this.repo.findById(id);
    }

    deleteUser(id: number): void {
        this.repo.delete(id);
        this.logAction('delete', id);
    }

    getStats(): Stats {
        return {
            total: this.nextId - 1,
            active: this.nextId - 1,
        };
    }

    private logAction(action: string, id: number): void {
        console.log(`[${action}] user_id=${id}`);
    }
}
