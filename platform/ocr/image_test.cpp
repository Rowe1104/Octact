#include "image.h"
#include <algorithm>
#include <cmath>
#include <iostream>

int main() {
  using namespace ocr;
  constexpr int w = 192, h = 96;
  Frame frame{w, h, std::vector<uint8_t>(w * h, 255)};
  std::vector<float> map(w * h, 0.f);
  if (!detect(map.data(), w, h, frame).empty())
    return 1;
  auto rect = [&](int x, int y, float score) {
    for (int j = y; j < y + 10; j++)
      for (int i = x; i < x + 38; i++)
        map[j * w + i] = score;
  };
  rect(0, 0, .98f);
  rect(100, 1, .95f);
  rect(50, 45, .3f);
  rect(154, 86, .85f);
  auto boxes = detect(map.data(), w, h, frame);
  if (boxes.size() != 3 || boxes.front().x != 0 || boxes.front().y != 0 ||
      boxes[1].x <= boxes[0].width || boxes.back().y <= 50)
    return 2;
  for (const auto &box : boxes) {
    if (box.x < 0 || box.y < 0 || box.x + box.width > w || box.y + box.height > h)
      return 3;
    std::vector<float> pixels(3 * 48 * (box.columns + 1));
    box.normalize(frame, pixels.data(), box.columns + 1);
    if (std::abs(pixels[0] - 1) > 1e-5 || pixels[box.columns] != 0)
      return 4;
  }
  // A rotated component must not be split into scanline fragments.
  std::fill(map.begin(), map.end(), 0.f);
  for (int x = 15; x < 125; x++)
    for (int y = 10 + x / 4; y < 21 + x / 4; y++)
      map[y * w + x] = 1;
  boxes = detect(map.data(), w, h, frame);
  if (boxes.size() != 1 || boxes[0].across.y <= 0)
    return 5;
  return 0;
}
