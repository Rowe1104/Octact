#pragma once
#include <cstdint>
#include <string>
#include <vector>

namespace ocr {
struct Limit {};
struct Frame {
  int width, height;
  std::vector<uint8_t> pixels;
  float sample(double x, double y) const;
};
struct Point {
  double x, y;
};
struct Region {
  int x, y, width, height;
  Point start, across, down;
  int columns;
  std::string text;
  float score = 0;
  void normalize(const Frame &image, float *dst, int stride) const;
};
std::vector<float> normalize(const Frame &, int w, int h);
std::vector<Region> detect(const float *map, int w, int h, const Frame &);
} // namespace ocr
