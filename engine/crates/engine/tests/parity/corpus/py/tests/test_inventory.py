import pytest

from harbor.inventory import Inventory, OutOfStock, release_reservation, reserve_stock


def test_reserve_stock_reduces_available():
    inv = Inventory(on_hand={"sku-1": 5})
    reserve_stock(inv, "sku-1", 3)
    assert inv.available("sku-1") == 2


def test_reserve_stock_refuses_overdraw():
    inv = Inventory(on_hand={"sku-1": 1})
    with pytest.raises(OutOfStock):
        reserve_stock(inv, "sku-1", 2)


def test_release_reservation():
    inv = Inventory(on_hand={"sku-1": 4})
    reserve_stock(inv, "sku-1", 4)
    release_reservation(inv, "sku-1", 4)
    assert inv.available("sku-1") == 4
