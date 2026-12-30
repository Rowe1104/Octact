#define ORT_API_MANUAL_INIT
#define NOMINMAX
#include "image.h"
#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <numeric>
#include <onnxruntime_cxx_api.h>
#ifdef _WIN32
#include <fcntl.h>
#include <io.h>
#include <windows.h>
#else
#include <dlfcn.h>
#include <sys/resource.h>
#endif

namespace {
using namespace std;
using namespace ocr;
namespace fs = std::filesystem;

struct Unavailable {};
struct DictionaryError {};

// The node sets cwd to its verified component lease and supplies no search
// path. Resolve only the fixed CPU runtime from that directory.
void loadRuntime() {
  // Reject arbitrary working directories even when the executable is
  // launched outside the node. All model paths are relative to this root.
#ifdef _WIN32
  vector<wchar_t> exe(32768);
  DWORD n = GetModuleFileNameW(nullptr, exe.data(), DWORD(exe.size()));
  if (!n || n >= exe.size())
    throw Unavailable{};
  auto root = fs::path(exe.data()).parent_path();
#else
  auto root = fs::read_symlink("/proc/self/exe").parent_path();
#endif
  if (!fs::equivalent(root, fs::current_path()))
    throw Unavailable{};
#ifdef _WIN32
  if (!SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32))
    throw Unavailable{};
  auto dll = LoadLibraryExW((fs::current_path() / L"onnxruntime.dll").c_str(), nullptr,
                            LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32);
  if (!dll)
    throw Unavailable{};
  auto symbol = GetProcAddress(dll, "OrtGetApiBase");
#else
  auto dll = dlopen((fs::current_path() / "libonnxruntime.so.1").c_str(), RTLD_NOW | RTLD_LOCAL);
  if (!dll)
    throw Unavailable{};
  auto symbol = dlsym(dll, "OrtGetApiBase");
#endif
  if (!symbol)
    throw Unavailable{};
  decltype(&OrtGetApiBase) getBase;
  static_assert(sizeof(getBase) == sizeof(symbol));
  memcpy(&getBase, &symbol, sizeof(symbol));
  auto api = getBase()->GetApi(ORT_API_VERSION);
  if (!api)
    throw Unavailable{};
  Ort::InitApi(api);
}

vector<string> dictionary() {
  ifstream file("models/keys.txt", ios::binary);
  vector<string> keys{""};
  for (string s; getline(file, s);) {
    if (s.empty() || s.size() > 4 || keys.size() > 18708 || s.find_first_of("\r\t ") != string::npos)
      throw DictionaryError{};
    keys.push_back(s);
  }
  if (!file.eof() || keys.size() != 18709)
    throw DictionaryError{};
  keys.emplace_back(" ");
  return keys;
}

Ort::SessionOptions options(Ort::Env &env) {
  env.DisableTelemetryEvents();
  Ort::SessionOptions opts;
  opts.SetIntraOpNumThreads(4);
  opts.SetInterOpNumThreads(1);
  opts.AddConfigEntry("session.intra_op.allow_spinning", "0");
  opts.SetLogSeverityLevel(4);
  return opts;
}

struct Engine {
  vector<string> keys = dictionary();
  Ort::Env env{ORT_LOGGING_LEVEL_FATAL, "ocr"};
  Ort::SessionOptions opts = options(env);
  Ort::Session det{env, ORT_TSTR("models/det.onnx"), opts};
  Ort::Session rec{env, ORT_TSTR("models/rec.onnx"), opts};
  Ort::MemoryInfo cpu = Ort::MemoryInfo::CreateCpu(OrtArenaAllocator, OrtMemTypeDefault);

  Ort::Value run(Ort::Session &session, vector<float> &pixels, int n, int w, int h) {
    int64_t shape[] = {n, 3, h, w};
    auto input = Ort::Value::CreateTensor<float>(cpu, pixels.data(), pixels.size(), shape, 4);
    const char *names[] = {"x", "fetch_name_0"};
    auto output = session.Run(Ort::RunOptions{nullptr}, names, &input, 1, names + 1, 1);
    if (output[0].GetTensorTypeAndShapeInfo().GetElementType() != ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT)
      throw Unavailable{};
    return std::move(output[0]);
  }

  vector<Region> locate(const Frame &frame) {
    double ratio = min(1., 960. / max(frame.width, frame.height));
    auto resize = [ratio](int size) { return max(1, int(nearbyint(size * ratio / 32))) * 32; };
    int w = resize(frame.width), h = resize(frame.height);
    auto pixels = normalize(frame, w, h);
    auto output = run(det, pixels, 1, w, h);
    if (output.GetTensorTypeAndShapeInfo().GetShape() != vector<int64_t>{1, 1, h, w})
      throw Unavailable{};
    return detect(output.GetTensorData<float>(), w, h, frame);
  }

  // Greedy CTC. Blank resets repetition. Report only retained symbols'
  // actual mean class score. This is not a calibrated probability.
  void decode(Region &region, const float *scores, int steps) {
    size_t prev = 0, count = 0;
    double sum = 0;
    for (int i = 0; i < steps; i++, scores += keys.size()) {
      size_t idx = max_element(scores, scores + keys.size()) - scores;
      if (idx && idx != prev) {
        region.text += keys[idx];
        sum += scores[idx];
        count++;
      }
      prev = idx;
    }
    if (!count)
      return;
    region.score = float(sum / count);
    if (!isfinite(region.score) || region.score < 0 || region.score > 1.00001f)
      throw Unavailable{};
    region.text.erase(0, region.text.find_first_not_of(' '));
    region.text.erase(region.text.find_last_not_of(' ') + 1);
    if (region.score < .5f)
      region.text.clear();
  }

  vector<Region> recognize(const Frame &frame) {
    auto regions = locate(frame);
    vector<size_t> order(regions.size());
    iota(order.begin(), order.end(), 0);
    stable_sort(order.begin(), order.end(),
                [&](size_t a, size_t b) { return regions[a].columns < regions[b].columns; });
    // Cap padded width per batch: 18710 float scores at each time step.
    size_t total = 0;
    for (size_t i = 0; i < order.size();) {
      int n = 1, w = max(160, regions[order[i]].columns);
      while (n < 6 && i + n < order.size()) {
        int next = max(w, regions[order[i + n]].columns);
        if (next * (n + 1) > 3200)
          break;
        w = next;
        n++;
      }
      total += w * n;
      if (total > 131072)
        throw Limit{};
      vector<float> pixels(n * 3 * 48 * w);
      for (int j = 0; j < n; j++)
        regions[order[i + j]].normalize(frame, pixels.data() + j * 3 * 48 * w, w);
      auto output = run(rec, pixels, n, w, 48);
      auto dims = output.GetTensorTypeAndShapeInfo().GetShape();
      if (dims.size() != 3 || dims[0] != n || dims[1] <= 0 || dims[1] > 512 ||
          size_t(dims[2]) != keys.size())
        throw Unavailable{};
      for (int j = 0; j < n; j++)
        decode(regions[order[i + j]], output.GetTensorData<float>() + j * dims[1] * keys.size(),
               int(dims[1]));
      i += n;
    }
    regions.erase(
        remove_if(regions.begin(), regions.end(), [](const Region &r) { return r.text.empty(); }),
        regions.end());
    return regions;
  }
};

// Dedicated pipes. All supported targets use little-endian uint32.
// Ready status precedes any frame, so bad components receive no pixels.
bool send(uint32_t value) { return fwrite(&value, 4, 1, stdout) == 1; }
void reply(const vector<Region> &regions) {
  size_t bytes = 0;
  for (auto &r : regions)
    bytes += r.text.size() + 1;
  if (bytes > 65536)
    throw Limit{};
  send(0);
  send(uint32_t(regions.size()));
  for (auto &r : regions) {
    send(r.x);
    send(r.y);
    send(r.width);
    send(r.height);
    send(uint32_t(lround(min(1.f, r.score) * 1000000)));
    send(uint32_t(r.text.size()));
    fwrite(r.text.data(), 1, r.text.size(), stdout);
  }
  fflush(stdout);
}
} // namespace

int main() {
#ifdef _WIN32
  SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX);
  _setmode(_fileno(stdin), _O_BINARY);
  _setmode(_fileno(stdout), _O_BINARY);
#else
  rlimit limit{0, 0};
  setrlimit(RLIMIT_CORE, &limit);
#endif
  try {
    loadRuntime();
    Engine engine;

    send(0x3152434f);
    fflush(stdout); // OCR1
    uint32_t header[2];
    while (fread(header, 4, 2, stdin) == 2) {
      auto w = header[0], h = header[1];
      if (!w || !h || w > 4096 || h > 4096 || w * h > (8u << 20))
        throw Limit{};
      Frame frame{int(w), int(h), vector<uint8_t>(w * h)};
      if (fread(frame.pixels.data(), 1, w * h, stdin) != w * h)
        return 1;
      reply(engine.recognize(frame));
    }
    return 0;
  } catch (const Limit &) {
    send(2);
  } catch (const DictionaryError &) {
    send(3);
  } catch (const bad_alloc &) {
    send(2);
  } catch (...) {
    send(1);
  }
  return 1;
}
