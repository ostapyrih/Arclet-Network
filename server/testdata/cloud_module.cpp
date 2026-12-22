// Test module of the cloud mailbox, built with the SDK's build_game.py flags:
// clang++ --target=wasm32 -c -std=c++20 -ffreestanding -mbulk-memory -Oz -fno-exceptions
//   -fno-rtti -I$SDK/sdk/include cloud_module.cpp -o m.o
// wasm-ld --no-entry --strip-all --max-memory=262144 m.o -o cloud_module.wasm
#include <arclet/cloud_server.h>

static unsigned char big[20000];

static arc::Task award(arc::Call &call) {
  arc::Document<256> doc;
  doc.set("score", 37);
  if (co_await arc::database.put("module-only", "round1", doc).schema(1)) call.reply(*(const int *)"true");
}

static arc::Task refuse() {
  arc::Document<64> doc;
  doc.set("score", 1);
  co_await arc::database.put("module-only", "refused", doc);
}

static arc::Task save(int value) {
  arc::Document<96> doc;
  doc.set("n", value);
  co_await arc::database.put("module-own", "nested", doc);
}

// One failed step answers its number.
static arc::Task everything(arc::Call &call) {
  int step = 0;
  auto check = [&](bool ok) { ++step; if (!ok && !call.input[60]) { call.input[60] = 1; call.reply(step); } };
  arc::Document<512> doc;
  char text[32];
  check((co_await arc::database.get("module-own", "a", doc)).missing());
  doc.set("name", "Їжак \"x\"\n");
  doc.set("n", -12345678901LL);
  doc.set("half", -0.5);
  doc.set("on", true);
  doc.setRaw("list", "[1,{\"n\":2}]");
  doc.set("n", 7);
  auto put = co_await arc::database.put("module-own", "a", doc).at(0);
  check(put.revision > 0);
  check((co_await arc::database.put("module-own", "a", doc).at(0)).conflict());
  arc::Document<512> back;
  auto got = co_await arc::database.get("module-own", "a", back);
  check(got && got.revision == put.revision && got.size == back.size());
  check(back.integer("n") == 7 && back.number("half") == -0.5 && back.boolean("on") && !back.has("no"));
  check(back.text("name", text, sizeof text) && text[sizeof "Їжак " - 1] == '"');
  const char *raw; unsigned length;
  check(back.raw("list", raw, length) && length == 11);
  back.remove("list");
  check(!back.has("list") && back.integer("n") == 7);
  arc::Document<16> tiny;
  check((co_await arc::database.get("module-own", "a", tiny)).status == 413);
  check((co_await arc::database.get("module-own", "bad key", back)).status == 400);
  check((co_await arc::database.get("nowhere", "a", back)).missing());
  co_await save(5);
  check((co_await arc::database.get("module-own", "nested", back)) && back.integer("n") == 5);
  check(bool(co_await arc::database.of(2).put("module-own", "a", back)));
  arc::CloudItem items[2];
  auto page = co_await arc::database.all("module-own", items, 2);
  check(page.size == 2 && page.more && items[0].owner == 1 && items[0].key[0] == 'a');
  page = co_await arc::database.all("module-own", items, 2, &items[1]);
  check(page.size == 1 && !page.more && items[0].owner == 2);
  page = co_await arc::database.list("module-own", items, 2, "a");
  check(page.size == 1 && items[0].key[0] == 'n');
  check(bool(co_await arc::database.erase("module-own", "nested")));
  for (unsigned i = 0; i < sizeof big; ++i) big[i] = (unsigned char)(i * 7 >> 3);
  check(bool(co_await arc::files.write("module-world", "big", big, sizeof big)));
  for (auto &b : big) b = 0;
  auto file = co_await arc::files.read("module-world", "big", big, sizeof big);
  bool same = file.size == sizeof big;
  for (unsigned i = 0; i < sizeof big; ++i) same = same && big[i] == (unsigned char)(i * 7 >> 3);
  check(same);
  save(9);  // finishes before the answer
  if (!call.input[60]) call.reply(100 + step);
}

ARC_SERVER_CALL(call) {
  if (call.is("award")) return award(call);
  if (call.is("refuse")) return refuse();
  if (call.is("everything")) return everything(call);
  if (call.is("health")) call.reply('k');
  return {};
}

// A world that lives in one file: loaded at the start, saved at the end.
static struct World { int starts, ticks; } world;
static bool loaded;

static arc::Task load() {
  auto got = co_await arc::files.read("module-world", "state", &world, sizeof world);
  if (!got && !got.missing()) co_return;
  world.starts++;
  loaded = true;
  arc::Document<96> doc;
  doc.set("starts", world.starts);
  co_await arc::database.put("module-only", "world", doc);
}
static arc::Task store() { co_await arc::files.write("module-world", "state", &world, sizeof world); }

ARC_SESSION_INIT(unsigned) { load(); return 1; }
int arc_event(int event, int, int) {
  if (event == ARC_TICK && loaded) world.ticks++;
  if (event == ARC_FINISH && loaded) store();
  return 0;
}
