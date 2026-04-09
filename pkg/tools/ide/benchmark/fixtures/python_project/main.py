from repository import InMemoryRepo
from service import UserService


def main():
    repo = InMemoryRepo()
    svc = UserService(repo)

    svc.register_user("alice")
    svc.register_user("bob")

    user = svc.get_user(1)
    if user:
        print(f"Found user: {user}")

    stats = svc.get_stats()
    print(f"Total users: {stats.total}")


if __name__ == "__main__":
    main()
