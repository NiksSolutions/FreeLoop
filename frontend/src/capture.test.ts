import assert from "node:assert/strict";
import { test } from "node:test";
import { openDictation, startCapture, type Capture } from "./capture.ts";

const settle = () => new Promise((r) => setTimeout(r, 5));
const late = <T>() => {
  let give!: (v: T) => void;
  let fail!: (err: unknown) => void;
  const p = new Promise<T>((yes, no) => ((give = yes), (fail = no)));
  return { p, give, fail };
};

// A page with a microphone that opens when the test says so.
function microphone() {
  const asked = late<unknown>();
  const heard = { on: false, closed: 0 };
  const stream = { getTracks: () => [{ stop: () => (heard.on = false) }] };
  class Context {
    sampleRate = 48000;
    audioWorklet = { addModule: () => Promise.resolve() };
    resume = () => Promise.resolve();
    close = () => (heard.closed++, Promise.resolve());
    createMediaStreamSource = () => ({ connect() {} });
  }
  class Node {
    port = {};
  }
  const set = (name: string, value: unknown) => Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
  set("AudioContext", Context);
  set("AudioWorkletNode", Node);
  set("navigator", { mediaDevices: { getUserMedia: () => asked.p } });
  return { heard, open: () => ((heard.on = true), asked.give(stream)), refuse: (err: unknown) => asked.fail(err) };
}

test("a microphone that opens after the user left is closed at once, whatever the engine does", async () => {
  const mic = microphone();
  const id = late<string>();
  const cancelled: string[] = [];
  const o = openDictation(startCapture(false, () => {}), id.p, (i) => cancelled.push(i));
  o.abandon();
  mic.open();
  await settle();
  assert.equal(mic.heard.on, false);
  assert.equal(mic.heard.closed, 1);
  // The engine's program ends once it is there.
  id.give("d1");
  await settle();
  assert.deepEqual(cancelled, ["d1"]);
});

test("one that was open already is closed too, while the engine is still starting", async () => {
  const mic = microphone();
  const o = openDictation(startCapture(false, () => {}), late<string>().p, () => {});
  mic.open();
  await settle();
  assert.equal(mic.heard.on, true);
  o.abandon();
  await settle();
  assert.equal(mic.heard.on, false);
});

test("when one of the two fails the other is let go, and the failure is told", async () => {
  const mic = microphone();
  const cancelled: string[] = [];
  const refused = openDictation(startCapture(false, () => {}), Promise.resolve("d1"), (i) => cancelled.push(i));
  mic.refuse(new Error("no"));
  await assert.rejects(refused.ready, /no/);
  await settle();
  assert.deepEqual(cancelled, ["d1"]);

  let stopped = 0;
  const capture: Capture = { stop: () => ({ samples: new Float32Array(0), rate: 1 }), cancel: () => stopped++ };
  const broken = openDictation(Promise.resolve(capture), Promise.reject(new Error("no model")), () => {});
  await assert.rejects(broken.ready, /no model/);
  await settle();
  assert.equal(stopped, 1);
});

test("nothing is let go when both are there and nobody left", async () => {
  const mic = microphone();
  const cancelled: string[] = [];
  const o = openDictation(startCapture(false, () => {}), Promise.resolve("d1"), (i) => cancelled.push(i));
  mic.open();
  const { id, capture } = await o.ready;
  assert.equal(id, "d1");
  assert.equal(mic.heard.on, true);
  assert.deepEqual(cancelled, []);
  capture.stop();
  assert.equal(mic.heard.on, false);
});
