"""Inventory models."""

MAX_ITEMS = 100


class Item:
    def __init__(self, name, price):
        self.name = name
        self.price = price

    def discounted(self, pct):
        return self.price * (1 - pct)


def total(items):
    return sum(i.price for i in items)
