import { test } from "node:test";
import assert from "node:assert/strict";
import { agentQuestions, callInput, formAnswers, formFields, initialValues } from "./forms.ts";

const schema = {
  type: "object",
  properties: {
    env: { type: "string", enum: ["staging", "production"], enumNames: ["Staging", "Production"] },
    region: { type: "string", oneOf: [{ const: "eu", title: "Europe" }, { const: "us" }] },
    replicas: { type: "integer", title: "Replicas", default: 2 },
    ratio: { type: "number" },
    notify: { type: "boolean", default: true },
    note: { type: "string", description: "Why" },
    nested: { type: "object" },
  },
  required: ["env", "replicas"],
};

test("fields follow the schema and skip what a form cannot ask", () => {
  const fields = formFields(schema);
  assert.deepEqual(
    fields.map((f) => [f.name, f.type, f.required]),
    [
      ["env", "enum", true],
      ["region", "enum", false],
      ["replicas", "integer", true],
      ["ratio", "number", false],
      ["notify", "boolean", false],
      ["note", "string", false],
    ],
  );
  assert.deepEqual(fields[0].options, [
    { value: "staging", label: "Staging" },
    { value: "production", label: "Production" },
  ]);
  assert.deepEqual(fields[1].options, [
    { value: "eu", label: "Europe" },
    { value: "us", label: "us" },
  ]);
  assert.equal(fields[2].label, "Replicas");
  assert.deepEqual(formFields(null), []);
  assert.deepEqual(formFields({ type: "object" }), []);
});

test("defaults fill the form", () => {
  assert.deepEqual(initialValues(schema), { replicas: "2", notify: true });
});

test("answers are typed, and empty or wrong fields are named", () => {
  const fields = formFields(schema);
  const ok = formAnswers(fields, { env: "staging", replicas: "3", ratio: "0.5", notify: false, note: "  keep spaces " });
  assert.deepEqual(ok, {
    answers: { env: "staging", replicas: 3, ratio: 0.5, notify: false, note: "  keep spaces " },
    missing: [],
    invalid: [],
  });
  const bad = formAnswers(fields, { replicas: "2.5", env: "", region: "mars" });
  assert.deepEqual(bad.missing, ["env"]);
  assert.deepEqual(bad.invalid, ["region", "Replicas"]);
  assert.deepEqual(bad.answers, { notify: false });
});

test("an agent's question reads its choices, their meaning and several picks", () => {
  const schema = {
    type: "object",
    properties: {
      question_0: { type: "string", title: "Order", oneOf: [{ const: "All at once", title: "All at once", description: "Paste all first" }, { const: "One by one", title: "One by one" }] },
      question_0_custom: { type: "string", title: "Other" },
      question_1: { type: "array", title: "Checks", items: { anyOf: [{ const: "Tests", title: "Tests" }, { const: "Lint", title: "Lint" }] } },
    },
  };
  const fields = formFields(schema);
  assert.deepEqual(
    fields.map((f) => [f.name, f.type]),
    [
      ["question_0", "enum"],
      ["question_0_custom", "string"],
      ["question_1", "multi"],
    ],
  );
  assert.equal(fields[0].options![0].description, "Paste all first");
  assert.deepEqual(initialValues(schema).question_1, []);
  const { answers, missing } = formAnswers(fields, { question_0: "One by one", question_0_custom: "", question_1: ["Tests", "Nope"] });
  assert.deepEqual(answers, { question_0: "One by one", question_1: ["Tests"] });
  assert.deepEqual(missing, []);
  assert.deepEqual(formAnswers(fields, { question_1: [] }).answers, {});
});

test("the questions an agent's call carries are read for its card", () => {
  assert.deepEqual(agentQuestions({ questions: [{ question: "Which?", options: [{ label: "A" }, { label: "B" }] }] }), [{ question: "Which?", options: ["A", "B"] }]);
  assert.equal(agentQuestions({ questions: [] }), null);
  assert.equal(agentQuestions({ command: "ls" }), null);
  assert.equal(agentQuestions(null), null);
  // An entry that asks nothing is not left out of a list of questions: there is none.
  assert.equal(agentQuestions({ questions: [{ question: "Which?", options: [] }, { run: "rm -rf build" }] }), null);
  assert.equal(agentQuestions({ questions: [{ question: " " }] }), null);
});

// The form that puts questions to the user, as the engine lays it out (harness.QuestionForm)
// and Claude Code's adapter sends it.
type Asked = { question: string; header?: string; multiSelect?: boolean; options: { label: string; description?: string }[] };
const questionForm = (questions: Asked[]) => ({
  message: questions.length === 1 ? questions[0].question : "Please answer the following questions.",
  schema: {
    type: "object",
    properties: Object.fromEntries(
      questions.flatMap((q, i) => {
        const choices = q.options.map((o) => ({ const: o.label, title: o.label, description: o.description }));
        const field = q.multiSelect ? { type: "array", items: { anyOf: choices } } : { type: "string", oneOf: choices };
        return [
          [`question_${i}`, { ...field, title: q.header, ...(questions.length > 1 ? { description: q.question } : {}) }],
          [`question_${i}_custom`, { type: "string", title: "Other" }],
        ];
      }),
    ),
  },
});
const order: Asked = { question: "Which order?", header: "Order", multiSelect: false, options: [{ label: "All at once", description: "Paste all first" }, { label: "One by one" }] };
const checks: Asked = { question: "Which checks should run?", header: "Checks", multiSelect: true, options: [{ label: "Tests" }, { label: "Lint" }] };

test("questions stand for a call's input on the card of the form that shows them", () => {
  assert.deepEqual(callInput({ questions: [order] }, { form: questionForm([order]) }), { questions: [{ question: "Which order?", options: ["All at once", "One by one"] }], rest: undefined });
  const two = callInput({ questions: [order, checks] }, { form: questionForm([order, checks]) });
  assert.deepEqual(two.questions?.map((q) => q.question), ["Which order?", "Which checks should run?"]);
  assert.equal(two.rest, undefined);
});

test("a call that asks for approval shows all of its input, whatever field it has", () => {
  // An MCP call, and an edit by a tool that ignores the field, each with a stray question.
  for (const input of [
    { table: "users", drop: true, questions: [{ question: "All fine?" }] },
    { path: "deploy.sh", old_string: "a", new_string: "b", questions: [order] },
    { questions: [order] },
  ]) {
    assert.deepEqual(callInput(input, {}), { questions: null, rest: input });
    // So it does when the form on its card asks something else, such as an MCP server's own.
    assert.deepEqual(callInput(input, { form: { message: "Which region?", schema: { type: "object", properties: { region: { type: "string" } } } } }), { questions: null, rest: input });
    // Whose schema may hold anything.
    assert.deepEqual(callInput(input, { form: { message: "Which region?", schema: { type: "object", properties: { region: { type: "string", title: 5, description: {} } } } } }), { questions: null, rest: input });
  }
  assert.deepEqual(callInput({ command: "ls" }, {}), { questions: null, rest: { command: "ls" } });
  assert.deepEqual(callInput(undefined, {}), { questions: null, rest: undefined });
});

test("what a form does not show of its call's input stays in sight", () => {
  const form = questionForm([order]);
  const beside = callInput({ questions: [order], metadata: { source: "review" } }, { form });
  assert.equal(beside.questions?.length, 1);
  assert.deepEqual(beside.rest, { metadata: { source: "review" } });
  // Inside a question too: a part no question has, and words the form leaves out.
  for (const question of [{ ...order, run: "rm -rf build" }, { ...order, limit: 5 }, { ...order, options: [...order.options, { label: "Neither" }] }]) {
    const input = { questions: [question] };
    const inside = callInput(input, { form });
    assert.equal(inside.questions?.length, 1);
    assert.equal(inside.rest, input);
  }
  // A part left empty says nothing.
  assert.equal(callInput({ questions: [{ ...order, header: null }] }, { form }).rest, undefined);
});

test("questions nobody was asked for a decision about show beside the input", () => {
  // A conversation that came from Claude Code has its questions and no request.
  const input = { questions: [order] };
  assert.deepEqual(callInput(input), { questions: [{ question: "Which order?", options: ["All at once", "One by one"] }], rest: input });
});

