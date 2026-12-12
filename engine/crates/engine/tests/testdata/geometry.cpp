#include <cmath>

namespace geo {

struct Point {
    double x;
    double y;
};

class Circle {
public:
    explicit Circle(double r) : radius(r) {}
    double area() const;

private:
    double radius;
};

double Circle::area() const {
    return M_PI * radius * radius;
}

double distance(const Point& a, const Point& b) {
    return std::hypot(a.x - b.x, a.y - b.y);
}

}  // namespace geo
