// The provider form's fields, and what saving them asks of the engine (PRV-001). Pure,
// so providerForm.test.ts covers them.
import type { PresetInfo, SaveProviderRequest } from "../bindings/github.com/FinanceNik/Freeloop/internal/engine/models";

export interface ProviderForm {
  id: string;
  preset: string;
  name: string;
  type: string;
  baseUrl: string;
  apiKey: string;
  defaultModel: string;
}

export const EMPTY_FORM: ProviderForm = { id: "", preset: "", name: "", type: "", baseUrl: "", apiKey: "", defaultModel: "" };

// presetOf maps a saved provider back to the preset it came from.
export function presetOf(p: { type: string; preset: string }): string {
  return p.type === "openai_compat" ? p.preset || "custom" : p.type;
}

// withPreset fills the form from a preset: its type, address and default model, and its
// name unless the provider is saved already under a name of its own.
export function withPreset(form: ProviderForm, p: PresetInfo): ProviderForm {
  return { ...form, preset: p.id, type: p.type, name: form.id ? form.name : p.name, baseUrl: p.baseUrl, defaultModel: p.defaultModel };
}

// saveRequest is what saving the form asks of the engine: the preset, which brings its
// headers, for an OpenAI-compatible endpoint only, and no address while it is still the
// preset's, so the provider goes on following the preset's.
export function saveRequest(form: ProviderForm, preset: PresetInfo | undefined): SaveProviderRequest {
  return {
    id: form.id,
    name: form.name,
    type: form.type,
    preset: form.type === "openai_compat" ? form.preset : "",
    baseUrl: form.baseUrl === preset?.baseUrl ? "" : form.baseUrl,
    apiKey: form.apiKey,
    defaultModel: form.defaultModel,
  };
}
