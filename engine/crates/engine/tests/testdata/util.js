const path = require("path");

class Cache {
  constructor() {
    this.items = new Map();
  }

  get(key) {
    return this.items.get(key);
  }
}

function joinAll(parts) {
  return parts.map((p) => path.join(p)).join(",");
}

const double = (n) => n * 2;

module.exports = { Cache, joinAll, double };
