import assert from "node:assert/strict";
import test from "node:test";
import {
  normalizeLoginUsername,
  parseRememberedTelegramMap,
  rememberedTelegramIDForUsername,
  telegramIdAsString,
  withRememberedTelegramID,
  withoutRememberedTelegramID,
} from "./rememberedTelegramId";

test("telegram ID stays a string", () => {
  assert.equal(telegramIdAsString(123456), "123456");
  assert.equal(telegramIdAsString("  987  "), "987");
  assert.equal(telegramIdAsString(null), "");
});

test("usernames are compared case-insensitively", () => {
  assert.equal(normalizeLoginUsername(" Admin "), "admin");
  const map = withRememberedTelegramID({}, "Admin", "111");
  assert.equal(rememberedTelegramIDForUsername(map, "admin"), "111");
  assert.equal(rememberedTelegramIDForUsername(map, "ADMIN"), "111");
});

test("remembered ID is bound to one username", () => {
  const map = withRememberedTelegramID(
    withRememberedTelegramID({}, "alice", "111"),
    "bob",
    "222",
  );
  assert.equal(rememberedTelegramIDForUsername(map, "alice"), "111");
  assert.equal(rememberedTelegramIDForUsername(map, "bob"), "222");
  assert.equal(rememberedTelegramIDForUsername(map, "carol"), "");
});

test("unchecking removes only that username", () => {
  const map = withoutRememberedTelegramID(
    withRememberedTelegramID(
      withRememberedTelegramID({}, "alice", "111"),
      "bob",
      "222",
    ),
    "alice",
  );
  assert.equal(rememberedTelegramIDForUsername(map, "alice"), "");
  assert.equal(rememberedTelegramIDForUsername(map, "bob"), "222");
});

test("empty telegram ID is not stored", () => {
  const map = withRememberedTelegramID({ alice: "111" }, "alice", "   ");
  assert.deepEqual(map, {});
});

test("corrupt storage is ignored", () => {
  assert.deepEqual(parseRememberedTelegramMap("{not-json"), {});
  assert.deepEqual(parseRememberedTelegramMap("[]"), {});
  assert.deepEqual(parseRememberedTelegramMap(JSON.stringify({ alice: 555 })), { alice: "555" });
});
