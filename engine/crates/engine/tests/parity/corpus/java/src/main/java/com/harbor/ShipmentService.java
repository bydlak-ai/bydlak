package com.harbor;

import java.time.LocalDate;
import java.util.ArrayList;
import java.util.List;

/** ShipmentService plans shipments and prices them by weight and distance. */
public class ShipmentService {
    private static final double BASE_FEE = 4.50;
    private static final double PER_KG = 1.20;
    private static final double PER_100_KM = 0.80;

    private final List<Shipment> scheduled = new ArrayList<>();

    public record Shipment(String orderId, double weightKg, int distanceKm, LocalDate pickup) {}

    /** Calculates the shipping cost for a package from its weight and the distance travelled. */
    public double calculateShippingCost(double weightKg, int distanceKm) {
        if (weightKg <= 0) {
            throw new IllegalArgumentException("weight must be positive");
        }
        double cost = BASE_FEE + weightKg * PER_KG + (distanceKm / 100.0) * PER_100_KM;
        return Math.round(cost * 100.0) / 100.0;
    }

    /** Schedules a pickup on the next working day. */
    public Shipment schedule(String orderId, double weightKg, int distanceKm, LocalDate today) {
        LocalDate pickup = today.plusDays(1);
        while (pickup.getDayOfWeek().getValue() > 5) {
            pickup = pickup.plusDays(1);
        }
        Shipment s = new Shipment(orderId, weightKg, distanceKm, pickup);
        scheduled.add(s);
        return s;
    }

    public List<Shipment> scheduled() {
        return List.copyOf(scheduled);
    }
}
