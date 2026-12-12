import { useMemo, useState } from "react";

export interface OrderRow {
  id: string;
  customer: string;
  totalCents: number;
  status: "pending" | "shipped" | "cancelled";
}

type SortKey = keyof OrderRow;

/** OrderTable lists orders and sorts them when a column header is clicked. */
export function OrderTable({ orders }: { orders: OrderRow[] }) {
  const [sortKey, setSortKey] = useState<SortKey>("id");
  const [ascending, setAscending] = useState(true);

  const sorted = useMemo(() => {
    const copy = [...orders];
    copy.sort((a, b) => (a[sortKey] < b[sortKey] ? -1 : a[sortKey] > b[sortKey] ? 1 : 0));
    return ascending ? copy : copy.reverse();
  }, [orders, sortKey, ascending]);

  const header = (key: SortKey, label: string) => (
    <th onClick={() => (key === sortKey ? setAscending(!ascending) : setSortKey(key))}>{label}</th>
  );

  return (
    <table>
      <thead>
        <tr>
          {header("id", "Order")}
          {header("customer", "Customer")}
          {header("totalCents", "Total")}
          {header("status", "Status")}
        </tr>
      </thead>
      <tbody>
        {sorted.map((o) => (
          <tr key={o.id}>
            <td>{o.id}</td>
            <td>{o.customer}</td>
            <td>{(o.totalCents / 100).toFixed(2)}</td>
            <td>{o.status}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
