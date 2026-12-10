// What stands between a phone and this computer (GUI-052). Settings, Phone reads the
// computer's Tailscale and says, step by step, what is in place and what is missing, so
// a pairing's address is not handed out before anything answers there. Its only runtime
// import is the translation module, so `node --test` can run it.

import { t } from "./i18n.ts";

// TailscaleState is the engine's TailscaleInfo, as far as this module reads it.
export interface TailscaleState {
  found: boolean;
  running: boolean;
  name: string;
  https: boolean;
  // serving says the tailnet's port reaches this app's phone server.
  serving: boolean;
  // servedElse is what the port serves when that is something else.
  servedElse?: string;
  error?: string;
}

export interface ReachStep {
  ok: boolean;
  text: string;
}

// reachSteps are what the phone needs of this computer's Tailscale, in the order to
// settle them: connected, HTTPS certificates, and the phone server served on the
// tailnet's port. While it is not connected the rest cannot be told, and is left out.
export function reachSteps(tail: TailscaleState, port: number): ReachStep[] {
  if (!tail.running) return [{ ok: false, text: t("phone.tailscale.notRunning") }];
  const connected = tail.name ? t("phone.tailscale.name", { name: tail.name }) : t("phone.tailscale.connected");
  const notServed = tail.servedElse ? t("phone.tailscale.servedElse", { port: String(port), target: tail.servedElse }) : t("phone.tailscale.notServed", { port: String(port) });
  return [
    { ok: true, text: connected },
    { ok: tail.https, text: t(tail.https ? "phone.tailscale.httpsOn" : "phone.tailscale.https") },
    { ok: tail.serving, text: tail.serving ? t("phone.tailscale.served", { port: String(port) }) : notServed },
  ];
}

// pairWarning says why the address a pairing shows would not answer yet, or "". Only
// where the phone's name for this computer is Tailscale's: under another name, a proxy
// of the user's own may serve it, which Tailscale does not tell.
export function pairWarning(tail: TailscaleState | null, host: string): string {
  if (!tail?.found || !host) return "";
  const tailscaleName = tail.name ? host === tail.name : host.endsWith(".ts.net");
  if (!tailscaleName) return "";
  if (!tail.running) return t("phone.pair.notConnected");
  if (!tail.serving) return t("phone.pair.notServed");
  return "";
}
