#include <algorithm>
#include <vector>

namespace geometry {

struct Point {
    double x, y;
    bool operator<(const Point& o) const { return x < o.x || (x == o.x && y < o.y); }
};

// Cross product of OA and OB; positive when O->A->B turns counter-clockwise.
static double cross(const Point& o, const Point& a, const Point& b) {
    return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
}

// ConvexHull returns the hull of the points in counter-clockwise order using
// Andrew's monotone chain algorithm, in O(n log n).
class ConvexHull {
public:
    static std::vector<Point> compute(std::vector<Point> pts) {
        if (pts.size() < 3) return pts;
        std::sort(pts.begin(), pts.end());
        std::vector<Point> hull(2 * pts.size());
        size_t k = 0;
        for (size_t i = 0; i < pts.size(); ++i) {
            while (k >= 2 && cross(hull[k - 2], hull[k - 1], pts[i]) <= 0) k--;
            hull[k++] = pts[i];
        }
        for (size_t i = pts.size() - 1, t = k + 1; i > 0; --i) {
            while (k >= t && cross(hull[k - 2], hull[k - 1], pts[i - 1]) <= 0) k--;
            hull[k++] = pts[i - 1];
        }
        hull.resize(k - 1);
        return hull;
    }
};

}  // namespace geometry
