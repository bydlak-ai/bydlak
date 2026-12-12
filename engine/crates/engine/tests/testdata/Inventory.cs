using System.Collections.Generic;

namespace Store
{
    public interface IStock
    {
        int Count();
    }

    public class Inventory : IStock
    {
        private readonly List<string> items = new List<string>();

        public void Add(string item)
        {
            items.Add(item);
        }

        public int Count()
        {
            return items.Count;
        }
    }

    public struct Slot
    {
        public int Index;
    }
}
