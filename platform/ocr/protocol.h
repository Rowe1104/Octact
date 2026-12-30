#pragma once
#include "image.h"
#include <algorithm>
#include <cmath>
#include <istream>
#include <new>
#include <ostream>
#include <string_view>

namespace ocr {
struct DictionaryError {};

// The pinned dictionary contains U+3000 and the decoder appends ASCII space.
// Match complete code points, not individual UTF-8 bytes. Leave nonblank
// segments (including internal spaces) and malformed data for the receiver.
inline bool blank(std::string_view text) {
  while (!text.empty()) {
    if (text.substr(0, 3) == "\xe3\x80\x80")
      text.remove_prefix(3);
    else if (text.front() == ' ' || (text.front() >= '\t' && text.front() <= '\r'))
      text.remove_prefix(1);
    else
      return false;
  }
  return true;
}

// Dedicated pipes. All supported targets use little-endian uint32.
inline void send(std::ostream &out, uint32_t value) {
  out.write(reinterpret_cast<const char *>(&value), sizeof value);
}

inline void reply(std::ostream &out, std::vector<Region> regions) {
  regions.erase(std::remove_if(regions.begin(), regions.end(), [](const Region &r) { return blank(r.text); }),
                regions.end());
  size_t bytes = 0;
  for (auto &r : regions)
    bytes += r.text.size() + 1;
  if (bytes > 65536)
    throw Limit{};
  send(out, 0);
  send(out, uint32_t(regions.size()));
  for (auto &r : regions) {
    send(out, r.x);
    send(out, r.y);
    send(out, r.width);
    send(out, r.height);
    send(out, uint32_t(std::lround(std::min(1.f, r.score) * 1000000)));
    send(out, uint32_t(r.text.size()));
    out.write(r.text.data(), r.text.size());
  }
  out.flush();
}

template <class Start> int serve(std::istream &in, std::ostream &out, Start start) {
  bool ready = false;
  try {
    auto engine = start();
    send(out, 0x3152434f); // OCR1 precedes any frame, so failed startup receives no pixels.
    if (!out.flush())
      return 1;
    ready = true;
    uint32_t header[2];
    while (in.read(reinterpret_cast<char *>(header), sizeof header)) {
      auto w = header[0], h = header[1];
      if (!w || !h || w > 4096 || h > 4096 || w * h > (8u << 20))
        throw Limit{};
      Frame frame{int(w), int(h), std::vector<uint8_t>(w * h)};
      if (!in.read(reinterpret_cast<char *>(frame.pixels.data()), w * h))
        return 1;
      reply(out, engine.recognize(frame));
      if (!out)
        return 1;
    }
    return in.eof() && !in.gcount() ? 0 : 1;
  } catch (const Limit &) {
    send(out, 2);
  } catch (const DictionaryError &) {
    send(out, 3);
  } catch (const std::bad_alloc &) {
    send(out, 2);
  } catch (...) {
    send(out, ready ? 4 : 1); // Execution failed vs engine unavailable.
  }
  out.flush();
  return 1;
}
} // namespace ocr
