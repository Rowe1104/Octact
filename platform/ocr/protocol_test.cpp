#include "protocol.h"
#include <sstream>
#include <stdexcept>

namespace {
using namespace ocr;

struct ScriptedEngine {
  int frame = 0;
  std::vector<Region> recognize(const Frame &) {
    if (++frame == 3)
      throw std::runtime_error("synthetic inference error");
    Region segment{};
    segment.width = segment.height = 1;
    segment.score = 0.875f;
    std::vector<Region> result;
    for (const char *text : {"", " ", "\xe3\x80\x80", "\t \xe3\x80\x80 "}) {
      segment.text = text;
      result.push_back(segment);
    }
    if (frame == 2) {
      segment.text = "A \xe3\x80\x80 B";
      result.push_back(segment);
    }
    return result;
  }
};

std::string words(std::initializer_list<uint32_t> fields) {
  return std::string(reinterpret_cast<const char *>(fields.begin()), fields.size() * sizeof(uint32_t));
}
} // namespace

int main() {
  const std::string frame = words({1, 1}) + "x";
  std::istringstream input(frame + frame + frame + frame);
  std::ostringstream startup;
  if (serve(input, startup, []() -> ScriptedEngine { throw std::runtime_error("missing runtime"); }) != 1 ||
      startup.str() != words({1}) || input.tellg() != 0)
    return 1;

  // One session: blank frame, mixed frame, execution exception. No exception
  // message or fourth reply can cross the pipe.
  std::ostringstream output;
  const std::string valid = "A \xe3\x80\x80 B";
  const auto expected = "OCR1" + words({0, 0, 0, 1, 0, 0, 1, 1, 875000, uint32_t(valid.size())}) +
                        valid + words({4});
  if (serve(input, output, [] { return ScriptedEngine{}; }) != 1 || output.str() != expected ||
      input.tellg() != std::streamoff(3 * frame.size()))
    return 2;

  std::ostringstream next;
  if (serve(input, next, [] { return ScriptedEngine{}; }) != 0 || next.str() != "OCR1" + words({0, 0}))
    return 3;
  return 0;
}
