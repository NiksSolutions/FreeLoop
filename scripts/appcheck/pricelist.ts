// A stand-in for the public price list that "Update prices" fetches (PRV-018): one model
// the app does not know, one whose price it knows otherwise, and enough others to be
// taken for the list.
import { createServer } from "node:http";

const chat = (input: number, output: number) => ({ litellm_provider: "openai", mode: "chat", input_cost_per_token: input / 1e6, output_cost_per_token: output / 1e6 });
const list: Record<string, unknown> = { "check-new-model": chat(7, 21), "gpt-4.1": chat(3, 9) };
for (let i = 0; i < 10; i++) list[`check-other-${i}`] = chat(1, 2);

createServer((_, res) => {
  res.setHeader("Content-Type", "text/plain");
  res.end(JSON.stringify(list));
}).listen(Number(process.argv[2]), "127.0.0.1");
