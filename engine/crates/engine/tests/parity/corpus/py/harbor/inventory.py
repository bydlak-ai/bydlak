"""Stock levels per warehouse and reservations for pending orders."""

from dataclasses import dataclass, field
from threading import Lock


class OutOfStock(Exception):
    """Raised when a reservation asks for more units than are available."""


@dataclass
class Inventory:
    """Units on hand and units reserved, per SKU."""

    on_hand: dict[str, int] = field(default_factory=dict)
    reserved: dict[str, int] = field(default_factory=dict)
    _lock: Lock = field(default_factory=Lock, repr=False)

    def available(self, sku: str) -> int:
        """Units that can still be reserved."""
        return self.on_hand.get(sku, 0) - self.reserved.get(sku, 0)

    def restock(self, sku: str, units: int) -> None:
        """Add delivered units to the stock on hand."""
        with self._lock:
            self.on_hand[sku] = self.on_hand.get(sku, 0) + units


def reserve_stock(inventory: Inventory, sku: str, units: int) -> None:
    """Hold units of a SKU for an order until it ships or is cancelled."""
    with inventory._lock:
        if inventory.available(sku) < units:
            raise OutOfStock(f"{sku}: only {inventory.available(sku)} available")
        inventory.reserved[sku] = inventory.reserved.get(sku, 0) + units


def release_reservation(inventory: Inventory, sku: str, units: int) -> None:
    """Give reserved units back, for example when an order is cancelled."""
    with inventory._lock:
        held = inventory.reserved.get(sku, 0)
        inventory.reserved[sku] = max(0, held - units)
