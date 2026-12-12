package com.harbor;

import static org.junit.jupiter.api.Assertions.assertEquals;

import java.time.LocalDate;
import org.junit.jupiter.api.Test;

class ShipmentServiceTest {
    @Test
    void costGrowsWithWeight() {
        ShipmentService s = new ShipmentService();
        assertEquals(6.9, s.calculateShippingCost(2.0, 0));
    }

    @Test
    void fridayOrdersShipOnMonday() {
        ShipmentService s = new ShipmentService();
        var shipment = s.schedule("o-1", 1.0, 10, LocalDate.of(2026, 12, 11));
        assertEquals(LocalDate.of(2026, 12, 14), shipment.pickup());
    }
}
