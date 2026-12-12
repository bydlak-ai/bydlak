using System;
using System.Collections.Generic;
using System.Linq;

namespace Harbor.Billing
{
    public record LineItem(string Sku, int Quantity, decimal UnitPrice);

    public record Invoice(string Number, DateTime IssuedAt, IReadOnlyList<LineItem> Items, decimal Subtotal, decimal Tax, decimal Total);

    /// <summary>Builds invoices for orders and computes the VAT on them.</summary>
    public class InvoiceGenerator
    {
        private readonly decimal _taxRate;
        private int _sequence;

        public InvoiceGenerator(decimal taxRate)
        {
            if (taxRate < 0) throw new ArgumentOutOfRangeException(nameof(taxRate));
            _taxRate = taxRate;
        }

        /// <summary>Computes the tax due on a subtotal, rounded to cents.</summary>
        public decimal ComputeTax(decimal subtotal) => Math.Round(subtotal * _taxRate, 2, MidpointRounding.AwayFromZero);

        /// <summary>Generates the next numbered invoice for a list of line items.</summary>
        public Invoice GenerateInvoice(IEnumerable<LineItem> items, DateTime now)
        {
            var list = items.ToList();
            var subtotal = list.Sum(i => i.Quantity * i.UnitPrice);
            var tax = ComputeTax(subtotal);
            _sequence++;
            return new Invoice($"INV-{now:yyyy}-{_sequence:D5}", now, list, subtotal, tax, subtotal + tax);
        }
    }
}
