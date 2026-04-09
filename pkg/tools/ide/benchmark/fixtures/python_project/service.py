from dataclasses import dataclass
from typing import Optional
from repository import Repository


@dataclass
class Stats:
    total: int
    active: int


class UserService:
    def __init__(self, repo: Repository):
        self._repo = repo
        self._next_id = 1

    def register_user(self, name: str) -> int:
        uid = self._next_id
        self._next_id += 1
        self._repo.save(uid, name)
        self._log_action("register", uid)
        return uid

    def get_user(self, uid: int) -> Optional[str]:
        return self._repo.find_by_id(uid)

    def delete_user(self, uid: int) -> None:
        self._repo.delete(uid)
        self._log_action("delete", uid)

    def get_stats(self) -> Stats:
        return Stats(total=self._next_id - 1, active=self._next_id - 1)

    def _log_action(self, action: str, uid: int) -> None:
        print(f"[{action}] user_id={uid}")
