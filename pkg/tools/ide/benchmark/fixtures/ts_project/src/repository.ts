export interface Repository {
    findById(id: number): string | undefined;
    save(id: number, data: string): void;
    delete(id: number): void;
}

export class InMemoryRepo implements Repository {
    private data: Map<number, string> = new Map();

    findById(id: number): string | undefined {
        return this.data.get(id);
    }

    save(id: number, data: string): void {
        this.data.set(id, data);
    }

    delete(id: number): void {
        this.data.delete(id);
    }
}
