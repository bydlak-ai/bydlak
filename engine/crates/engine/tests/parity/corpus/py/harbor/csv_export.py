"""Export orders to CSV for the finance team."""

import csv
from collections.abc import Iterable
from pathlib import Path

COLUMNS = ["order_id", "customer", "placed_at", "total_cents", "currency", "status"]


def export_orders_csv(orders: Iterable[dict], path: Path) -> int:
    """Write one row per order to a CSV file and return the number of rows."""
    count = 0
    with path.open("w", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=COLUMNS, extrasaction="ignore")
        writer.writeheader()
        for order in orders:
            writer.writerow(order)
            count += 1
    return count
