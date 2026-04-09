from abc import ABC, abstractmethod
from typing import Optional


class Repository(ABC):
    @abstractmethod
    def find_by_id(self, id: int) -> Optional[str]:
        ...

    @abstractmethod
    def save(self, id: int, data: str) -> None:
        ...

    @abstractmethod
    def delete(self, id: int) -> None:
        ...


class InMemoryRepo(Repository):
    def __init__(self):
        self._data: dict[int, str] = {}

    def find_by_id(self, id: int) -> Optional[str]:
        return self._data.get(id)

    def save(self, id: int, data: str) -> None:
        self._data[id] = data

    def delete(self, id: int) -> None:
        self._data.pop(id, None)
