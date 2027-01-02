// Forms for an MCP server's request for input (MCP-008) and an agent's questions
// (HRN-021). The asker sends a flat JSON Schema object of strings, numbers, booleans,
// enums and lists of enum values to choose several of; the card shows one field per
// property and sends the answers back.

export interface FormField {
  name: string;
  label: string;
  description?: string;
  type: "string" | "number" | "integer" | "boolean" | "enum" | "multi";
  options?: { value: string; label: string; description?: string }[];
  required: boolean;
  format?: string;
}

export type FormValues = Record<string, string | boolean | string[]>;

type Prop = {
  type?: string;
  title?: string;
  description?: string;
  enum?: unknown[];
  enumNames?: unknown[];
  oneOf?: Choice[];
  items?: { enum?: unknown[]; anyOf?: Choice[]; oneOf?: Choice[] };
  format?: string;
  default?: unknown;
};

type Choice = { const?: unknown; title?: string; description?: string };

// choices reads titled enum options, with what each means when given.
function choices(list: unknown): FormField["options"] | null {
  if (!Array.isArray(list) || !list.every((o) => o && typeof o === "object" && "const" in o)) return null;
  return (list as Choice[]).map((o) => ({ value: String(o.const), label: o.title || String(o.const), ...(o.description ? { description: String(o.description) } : {}) }));
}

// formFields reads the fields from a schema; properties of a kind the
// specification does not allow (objects, arrays) are left out.
export function formFields(schema: unknown): FormField[] {
  const s = schema as { properties?: Record<string, Prop>; required?: unknown[] } | null;
  if (!s || typeof s !== "object" || !s.properties || typeof s.properties !== "object") return [];
  const required = new Set(Array.isArray(s.required) ? s.required.map(String) : []);
  const out: FormField[] = [];
  for (const [name, p] of Object.entries(s.properties)) {
    if (!p || typeof p !== "object") continue;
    const base = { name, label: p.title || name, description: p.description, required: required.has(name) };
    if (Array.isArray(p.enum)) {
      const names = Array.isArray(p.enumNames) ? p.enumNames : [];
      out.push({ ...base, type: "enum", options: p.enum.map((v, i) => ({ value: String(v), label: String(names[i] ?? v) })) });
    } else if (choices(p.oneOf)) {
      out.push({ ...base, type: "enum", options: choices(p.oneOf)! });
    } else if (p.type === "array" && p.items) {
      const listed = Array.isArray(p.items.enum) ? p.items.enum.map((v) => ({ value: String(v), label: String(v) })) : (choices(p.items.anyOf) ?? choices(p.items.oneOf));
      if (listed) out.push({ ...base, type: "multi", options: listed });
    } else if (p.type === "string" || p.type === "number" || p.type === "integer" || p.type === "boolean") {
      out.push({ ...base, type: p.type, format: p.format });
    }
  }
  return out;
}

// initialValues fills each field with the schema's default, if any.
export function initialValues(schema: unknown): FormValues {
  const props = (schema as { properties?: Record<string, Prop> } | null)?.properties ?? {};
  const out: FormValues = {};
  for (const f of formFields(schema)) {
    const d = props[f.name]?.default;
    if (f.type === "boolean") out[f.name] = d === true;
    else if (f.type === "multi") out[f.name] = Array.isArray(d) ? d.map(String) : [];
    else if (d !== undefined && d !== null) out[f.name] = String(d);
  }
  return out;
}

// formAnswers turns what the user entered into the answers to send: numbers
// as numbers, empty optional fields left out. missing names the required
// fields still empty, and invalid those that are not numbers.
export function formAnswers(
  fields: FormField[],
  values: FormValues,
): { answers: Record<string, unknown>; missing: string[]; invalid: string[] } {
  const answers: Record<string, unknown> = {};
  const missing: string[] = [];
  const invalid: string[] = [];
  for (const f of fields) {
    const v = values[f.name];
    if (f.type === "boolean") {
      answers[f.name] = v === true;
      continue;
    }
    if (f.type === "multi") {
      const picked = (Array.isArray(v) ? v : []).filter((x) => f.options?.some((o) => o.value === x));
      if (picked.length) answers[f.name] = picked;
      else if (f.required) missing.push(f.label);
      continue;
    }
    const text = typeof v === "string" ? v.trim() : "";
    if (text === "") {
      if (f.required) missing.push(f.label);
      continue;
    }
    if (f.type === "number" || f.type === "integer") {
      const n = Number(text);
      if (!Number.isFinite(n) || (f.type === "integer" && !Number.isInteger(n))) invalid.push(f.label);
      else answers[f.name] = n;
      continue;
    }
    if (f.type === "enum" && f.options && !f.options.some((o) => o.value === text)) {
      invalid.push(f.label);
      continue;
    }
    answers[f.name] = f.type === "string" ? (typeof v === "string" ? v : "") : text;
  }
  return { answers, missing, invalid };
}

export interface AgentQuestion {
  question: string;
  options: string[];
}

// agentQuestions reads the questions an agent's call carries (HRN-021): Claude Code's
// AskUserQuestion and the built-in agent's ask_user. A list with an entry that asks
// nothing is not read as questions, which would leave that entry out unsaid.
export function agentQuestions(input: unknown): AgentQuestion[] | null {
  const list = (input as { questions?: unknown } | null)?.questions;
  if (!Array.isArray(list) || list.length === 0) return null;
  const out: AgentQuestion[] = [];
  for (const q of list as ({ question?: unknown; options?: unknown } | null)[]) {
    if (!q || typeof q.question !== "string" || q.question.trim() === "") return null;
    out.push({
      question: q.question,
      options: Array.isArray(q.options) ? q.options.map((o) => (o && typeof o === "object" ? String((o as { label?: unknown }).label ?? "") : String(o))).filter(Boolean) : [],
    });
  }
  return out;
}

// callInput is how a call's card shows what the call was given (HRN-021): the questions it
// asks, if that is what it does, and the rest of its input. A field named questions does
// not say so: any tool may take one, and the built-in tools ignore one they do not know,
// so an agent can put it on any call. The form of its request says so, by showing the
// questions, and what the form does not show stays in the rest. A call judged without
// such a form asks no questions. One that was never judged, as in a conversation that came
// from Claude Code (SES-020), may have asked some: they show beside its whole input.
export function callInput(
  input: unknown,
  permission?: { form?: { message: string; schema?: unknown } | null } | null,
): { questions: AgentQuestion[] | null; rest?: unknown } {
  const questions = agentQuestions(input);
  if (!questions || !permission) return { questions, rest: input };
  const words = permission.form ? formWords(permission.form) : [];
  if (!questions.every((q) => allShown(q.question, words))) return { questions: null, rest: input };
  const { questions: entries, ...others } = input as Record<string, unknown>;
  if (!allShown(entries, words)) return { questions, rest: input };
  return { questions, rest: Object.keys(others).length > 0 ? others : undefined };
}

// formWords is what a form says: its message and, for each field and each of its choices,
// the label and the description. An MCP server writes its own schema, where these may be
// anything but text.
function formWords(form: { message: string; schema?: unknown }): string[] {
  const said = formFields(form.schema).flatMap((f) => [f, ...(f.options ?? [])]);
  return [form.message, ...said.flatMap((s) => [s.label, s.description ?? ""])].filter((w) => typeof w === "string");
}

// The parts a question and its options have (harness.Question).
const QUESTION_PARTS = ["question", "header", "options", "multiSelect", "label", "description"];

// allShown says whether v, a call's questions or a part of them, holds nothing but what a
// form with these words shows: a part that questions do not have has no place in it.
function allShown(v: unknown, words: readonly string[]): boolean {
  if (typeof v === "string") return words.some((w) => w.includes(v.trim()));
  if (Array.isArray(v)) return v.every((x) => allShown(x, words));
  if (v && typeof v === "object") return Object.entries(v).every(([part, x]) => QUESTION_PARTS.includes(part) && allShown(x, words));
  // A flag such as multiSelect, which the kind of choice shows, or a part left empty.
  return v === null || typeof v === "boolean";
}

