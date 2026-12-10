import assert from "node:assert/strict";
import { test } from "node:test";
import { setLanguage } from "./i18n.ts";
import { pairWarning, reachSteps, type TailscaleState } from "./phoneReach.ts";

const tail = (over: Partial<TailscaleState>): TailscaleState => ({ found: true, running: true, name: "mac.tail1.ts.net", https: true, serving: true, ...over });

// GUI-052: found on 2026-12-08, when a phone was paired to an address nothing served:
// the page showed the command to run and never said it had not been run.
test("the Phone page says which step of reaching this computer is missing", () => {
  setLanguage("en");
  assert.deepEqual(
    reachSteps(tail({}), 8443).map((s) => s.ok),
    [true, true, true],
  );
  const notServed = reachSteps(tail({ serving: false }), 8443);
  assert.deepEqual(
    notServed.map((s) => s.ok),
    [true, true, false],
  );
  assert.match(notServed[2].text, /Nothing is served on port 8443 yet/);
  assert.match(reachSteps(tail({ serving: false, servedElse: "http://127.0.0.1:3000" }), 8443)[2].text, /port 8443 serves something else, http:\/\/127\.0\.0\.1:3000/i);
  assert.equal(reachSteps(tail({ https: false }), 8443)[1].ok, false);
  // Not connected: the rest cannot be told.
  const off = reachSteps(tail({ running: false, name: "", https: false, serving: false }), 8443);
  assert.equal(off.length, 1);
  assert.equal(off[0].ok, false);
});

test("pairing warns when the address it shows would not answer", () => {
  setLanguage("en");
  assert.equal(pairWarning(tail({}), "mac.tail1.ts.net"), "");
  assert.match(pairWarning(tail({ serving: false }), "mac.tail1.ts.net"), /Nothing serves this address yet/);
  assert.match(pairWarning(tail({ running: false, name: "", serving: false }), "mac.tail1.ts.net"), /not connected/);
  // Another name may be served by a proxy of the user's own, which Tailscale does not tell.
  assert.equal(pairWarning(tail({ serving: false }), "phone.example.com"), "");
  assert.equal(pairWarning(tail({ found: false, running: false, serving: false }), "mac.tail1.ts.net"), "");
  assert.equal(pairWarning(null, "mac.tail1.ts.net"), "");
  setLanguage("de");
  assert.match(pairWarning(tail({ serving: false }), "mac.tail1.ts.net"), /Unter dieser Adresse/);
  setLanguage("en");
});
