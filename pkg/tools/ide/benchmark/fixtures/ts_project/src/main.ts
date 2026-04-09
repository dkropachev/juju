import { InMemoryRepo } from './repository';
import { UserService } from './service';

function main(): void {
    const repo = new InMemoryRepo();
    const svc = new UserService(repo);

    svc.registerUser('alice');
    svc.registerUser('bob');

    const user = svc.getUser(1);
    if (user) {
        console.log(`Found user: ${user}`);
    }

    const stats = svc.getStats();
    console.log(`Total users: ${stats.total}`);
}

main();
