#include "image.h"
#include <algorithm>
#include <cmath>
#include <tuple>

namespace ocr {
using namespace std;

float Frame::sample(double x, double y) const {
  x = clamp(x, 0., double(width - 1));
  y = clamp(y, 0., double(height - 1));
  int l = int(x), t = int(y), r = min(l + 1, width - 1), b = min(t + 1, height - 1);
  auto row = [&](int i) {
    return pixels[i * width + l] * (1 - (x - l)) + pixels[i * width + r] * (x - l);
  };
  return float(row(t) * (1 - (y - t)) + row(b) * (y - t));
}

vector<float> normalize(const Frame &image, int w, int h) {
  vector<float> input(3 * w * h);
  constexpr float mean[] = {.485f, .456f, .406f}, sd[] = {.229f, .224f, .225f};
  for (int y = 0; y < h; y++)
    for (int x = 0; x < w; x++) {
      float v = round(image.sample((x + .5) * image.width / w - .5, (y + .5) * image.height / h - .5)) /
                255.f;
      for (int k = 0; k < 3; k++)
        input[(k * h + y) * w + x] = (v - mean[k]) / sd[k];
    }
  return input;
}

static Point operator+(Point a, Point b) { return {a.x + b.x, a.y + b.y}; }
static Point operator-(Point a, Point b) { return {a.x - b.x, a.y - b.y}; }
static Point operator*(Point a, double s) { return {a.x * s, a.y * s}; }
static double dot(Point a, Point b) { return a.x * b.x + a.y * b.y; }
static double len(Point a) { return hypot(a.x, a.y); }

// Convex hull of the foreground boundary. Each edge is a candidate axis
// for the minimum-area rectangle of a connected DB probability island.
static vector<Point> hull(vector<Point> &points) {
  sort(points.begin(), points.end(), [](Point a, Point b) { return tie(a.x, a.y) < tie(b.x, b.y); });
  vector<Point> out;
  for (int pass = 0; pass < 2; pass++) {
    auto base = out.size();
    for (Point p : points) {
      while (out.size() >= base + 2) {
        auto u = out.back() - out[out.size() - 2], v = p - out.back();
        if (u.x * v.y > u.y * v.x)
          break;
        out.pop_back();
      }
      out.push_back(p);
    }
    out.pop_back();
    reverse(points.begin(), points.end());
  }
  return out;
}

struct Box {
  Point u{}, v{};
  double l = 0, t = 0, r = 0, b = 0;
  double width() const { return r - l; }
  double height() const { return b - t; }
  Point corner(double x, double y) const { return u * x + v * y; }
};
static Box enclosing(const vector<Point> &p) {
  Box best;
  double area = 1e20;
  for (size_t i = 0; i < p.size(); i++) {
    auto u = p[(i + 1) % p.size()] - p[i];
    u = u * (1. / len(u));
    if (abs(u.y) > abs(u.x))
      u = {u.y, -u.x};
    if (u.x < 0)
      u = u * (-1);
    Box box{u, {-u.y, u.x}, 1e6, 1e6, -1e6, -1e6};
    for (Point a : p) {
      auto x = dot(a, u), y = dot(a, box.v);
      box.l = min(box.l, x);
      box.r = max(box.r, x);
      box.t = min(box.t, y);
      box.b = max(box.b, y);
    }
    if (box.width() * box.height() < area) {
      best = box;
      area = box.width() * box.height();
    }
  }
  return best;
}

static Region expand(const Box &box, int w, int h, const Frame &im) {
  // Parallel expansion of a rectangular contour by area * unclip / perimeter.
  double d = box.width() * box.height() * 1.4 / (2 * (box.width() + box.height()));
  auto at = [&](double a, double b) {
    auto p = box.corner(a, b);
    return Point{clamp(p.x * im.width / w, 0., double(im.width - 1)),
                 clamp(p.y * im.height / h, 0., double(im.height - 1))};
  };
  Point a = at(box.l - d, box.t - d), b = at(box.r + d, box.t - d), c = at(box.l - d, box.b + d),
        e = at(box.r + d, box.b + d);
  int l = int(min({a.x, b.x, c.x, e.x})), t = int(min({a.y, b.y, c.y, e.y}));
  int r = int(ceil(max({a.x, b.x, c.x, e.x}))), bottom = int(ceil(max({a.y, b.y, c.y, e.y})));
  Point across = b - a, down = c - a;
  if (len(down) >= 1.5 * len(across)) {
    a = b;
    Point old = across;
    across = down;
    down = old * (-1);
  }
  int columns = 0;
  if (min(len(across), len(down)) >= 3)
    columns = int(ceil(48. * int(len(across)) / int(len(down))));
  if (columns > 3200)
    throw Limit{};
  return {l, t, r - l, bottom - t, a, across, down, columns, {}};
}

vector<Region> detect(const float *map, int w, int h, const Frame &im) {
  vector<uint8_t> seen(w * h);
  vector<int> queue;
  vector<Point> border;
  vector<Region> out;
  int candidates = 0;
  for (int i = 0; i < w * h; i++) {
    if (seen[i] || map[i] <= .2f)
      continue;
    seen[i] = 1;
    queue.clear();
    queue.push_back(i);
    border.clear();
    for (size_t j = 0; j < queue.size(); j++) {
      int x = queue[j] % w, y = queue[j] / w;
      bool boundary = false;
      for (int dy = -1; dy <= 1; dy++)
        for (int dx = -1; dx <= 1; dx++) {
          int u = x + dx, v = y + dy, k = v * w + u;
          if (u < 0 || v < 0 || u >= w || v >= h || map[k] <= .2f) {
            boundary = true;
            continue;
          }
          if (!seen[k]) {
            queue.push_back(k);
            seen[k] = 1;
          }
        }
      if (boundary)
        border.push_back({double(x), double(y)});
    }
    if (border.size() < 4)
      continue;
    if (++candidates > 3000)
      throw Limit{};
    auto box = enclosing(hull(border));
    if (min(box.width(), box.height()) < 3)
      continue;
    double sum = 0;
    int count = 0;
    auto center = box.corner((box.l + box.r) / 2, (box.t + box.b) / 2);
    auto rx = (abs(box.u.x) * box.width() + abs(box.v.x) * box.height()) / 2 + 2;
    auto ry = (abs(box.u.y) * box.width() + abs(box.v.y) * box.height()) / 2 + 2;
    for (int y = max(0, int(center.y - ry)); y < min(h, int(center.y + ry) + 1); y++)
      for (int x = max(0, int(center.x - rx)); x < min(w, int(center.x + rx) + 1); x++) {
        Point p{double(x), double(y)};
        double dx = dot(p, box.u), dy = dot(p, box.v);
        if (dx >= box.l - .5 && dx <= box.r + .5 && dy >= box.t - .5 && dy <= box.b + .5) {
          sum += map[y * w + x];
          count++;
        }
      }
    if (!count || sum / count < .45)
      continue;
    auto region = expand(box, w, h, im);
    if (region.columns > 0)
      out.push_back(region);
    if (out.size() > 512)
      throw Limit{};
  }
  sort(out.begin(), out.end(),
       [](const Region &a, const Region &b) { return tie(a.y, a.x) < tie(b.y, b.x); });
  // Local insertion avoids using a non-transitive tolerance in std::sort.
  for (size_t i = 1; i < out.size(); i++)
    for (size_t j = i; j > 0 && abs(out[j - 1].y - out[j].y) < 10 && out[j - 1].x > out[j].x; j--)
      swap(out[j - 1], out[j]);
  return out;
}

void Region::normalize(const Frame &image, float *dst, int stride) const {
  for (int y = 0; y < 48; y++)
    for (int x = 0; x < columns; x++) {
      auto p = start + across * ((x + .5) / columns - .5 / int(len(across))) +
               down * ((y + .5) / 48 - .5 / int(len(down)));
      float v = image.sample(p.x, p.y) / 127.5f - 1;
      for (int k = 0; k < 3; k++)
        dst[(k * 48 + y) * stride + x] = v;
    }
}
} // namespace ocr
