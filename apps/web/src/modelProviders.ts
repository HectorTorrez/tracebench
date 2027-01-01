import { tr } from "./i18n";

export const OPENAI_PRESETS = ["openai/gpt-4.1", "openai/gpt-4.1-mini", "openai/gpt-4o", "openai/gpt-4o-mini", "openai/o3-mini"];
export const OPENROUTER_PRESETS = ["openrouter/anthropic/claude-sonnet-4", "openrouter/openai/gpt-4o", "openrouter/google/gemini-2.5-pro"];
export const GOOGLE_PRESETS = ["google/gemini-2.5-flash", "google/gemini-2.5-pro"];

export type Provider = "simulated" | "plan" | "anthropic" | "openai" | "openrouter" | "google" | "custom";

export const usesPlan = (model: string) => /^(claude-code|codex|antigravity|gemini|ollama|opencode)\//.test(model);

export function providerOf(model: string, baseUrl: string): Provider {
  if (!model) return "simulated";
  if (usesPlan(model)) return "plan";
  if (baseUrl) return "custom";
  if (model.startsWith("openai/")) return "openai";
  if (model.startsWith("openrouter/")) return "openrouter";
  if (model.startsWith("google/")) return "google";
  return "anthropic";
}

export function keyLabel(provider: Provider) {
  switch (provider) {
    case "anthropic": return tr("Anthropic API key");
    case "openai": return tr("OpenAI API key");
    case "openrouter": return tr("OpenRouter API key");
    case "google": return tr("Google Gemini API key");
    default: return tr("API key");
  }
}

export function presetsFor(provider: Provider, anthropicModels: string[]): string[] {
  switch (provider) {
    case "anthropic": return anthropicModels;
    case "openai": return OPENAI_PRESETS;
    case "openrouter": return OPENROUTER_PRESETS;
    case "google": return GOOGLE_PRESETS;
    default: return [];
  }
}

export function defaultModelFor(provider: Provider, anthropicModels: string[], currentModel: string, plans: string[] = []): string {
  switch (provider) {
    case "simulated": return "";
    case "plan": return plans[0] ?? "";
    case "anthropic": return anthropicModels[0] ?? "";
    case "openai": return OPENAI_PRESETS[0]!;
    case "openrouter": return OPENROUTER_PRESETS[0]!;
    case "google": return GOOGLE_PRESETS[0]!;
    case "custom": return currentModel.startsWith("openai/") ? currentModel : "openai/gpt-4o-mini";
  }
}

export function modelPlaceholder(provider: Provider): string {
  if (provider === "openrouter") return "openrouter/anthropic/claude-sonnet-4";
  if (provider === "google") return "google/gemini-2.5-flash";
  return "openai/gpt-4.1";
}

export function apiProviderOptions() {
  return [
    { value: "anthropic", label: "Anthropic (Claude)" },
    { value: "openai", label: "OpenAI" },
    { value: "openrouter", label: "OpenRouter" },
    { value: "google", label: "Google Gemini" },
    { value: "custom", label: tr("Custom OpenAI-compatible") },
  ];
}
