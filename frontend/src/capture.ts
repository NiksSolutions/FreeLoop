import { level, SPEECH_RATE } from "./voice.ts";

// The microphone's side of voice input (GUI-050), apart from its button (Dictation.tsx).

// A recording under way.
export interface Capture {
  stop(): { samples: Float32Array; rate: number };
  cancel(): void;
}

// startCapture records from the default microphone. The audio context is made at
// once, inside the click that asked for it: made later, WebKit keeps it silent.
// scripted, for `make check-app`, records a tone instead, as no microphone is there.
export function startCapture(scripted: boolean, onLevel: (n: number) => void): Promise<Capture> {
  const blocks: Float32Array[] = [];
  if (scripted) {
    let n = 0;
    const timer = setInterval(() => {
      const b = Float32Array.from({ length: SPEECH_RATE / 10 }, (_, i) => 0.3 * Math.sin((2 * Math.PI * 220 * (n + i)) / SPEECH_RATE));
      n += b.length;
      blocks.push(b);
      onLevel(level(b));
    }, 100);
    const end = () => clearInterval(timer);
    return Promise.resolve({ stop: () => (end(), { samples: join(blocks), rate: SPEECH_RATE }), cancel: end });
  }
  const ctx = new AudioContext();
  const resumed = ctx.resume();
  let stream: MediaStream | null = null;
  const close = () => {
    stream?.getTracks().forEach((track) => track.stop());
    ctx.close().catch(() => {});
  };
  return (async () => {
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
      await resumed;
      await ctx.audioWorklet.addModule("/capture-worklet.js");
      const node = new AudioWorkletNode(ctx, "capture");
      node.port.onmessage = (e: MessageEvent<Float32Array>) => {
        blocks.push(e.data);
        onLevel(level(e.data));
      };
      ctx.createMediaStreamSource(stream).connect(node);
    } catch (err) {
      close();
      throw err;
    }
    return { stop: () => (close(), { samples: join(blocks), rate: ctx.sampleRate }), cancel: close };
  })();
}

function join(blocks: Float32Array[]): Float32Array {
  const out = new Float32Array(blocks.reduce((n, b) => n + b.length, 0));
  let at = 0;
  for (const b of blocks) {
    out.set(b, at);
    at += b.length;
  }
  return out;
}

// A dictation being opened: the microphone and the engine's speech program, whichever
// comes first.
export interface Opening {
  // Both are there; it fails when either does, with the other let go.
  ready: Promise<{ id: string; capture: Capture }>;
  // abandon lets go of both, each as soon as it is there, whatever the other does: a
  // microphone that opened after the user left recorded on with nothing on screen to
  // stop it (issue 154).
  abandon(): void;
}

export function openDictation(capture: Promise<Capture>, id: Promise<string>, cancel: (id: string) => void): Opening {
  let gone = false;
  const abandon = () => {
    if (gone) return;
    gone = true;
    capture.then(
      (c) => c.cancel(),
      () => {},
    );
    id.then(cancel, () => {});
  };
  const ready = Promise.all([id, capture]).then(
    ([id, capture]) => ({ id, capture }),
    (err) => {
      abandon();
      throw err;
    },
  );
  return { ready, abandon };
}
