package shop;

import java.util.List;

public class Shop {
    private final List<String> items;

    public Shop(List<String> items) {
        this.items = items;
    }

    public int count() {
        return items.size();
    }
}

interface Priced {
    double price();
}

enum Currency {
    EUR,
    USD
}
