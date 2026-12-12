"""Deprecated payment helpers kept for the v1 API. Use harbor.payments."""

import warnings

from harbor.payments import charge_card


def charge(order_id, token, amount):
    """Old name for charge_card; amounts were in whole euros."""
    warnings.warn("legacy.old_payments.charge is deprecated", DeprecationWarning)
    return charge_card(order_id, token, int(amount * 100))
