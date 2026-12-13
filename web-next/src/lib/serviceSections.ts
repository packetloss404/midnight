export const SERVICE_SECTIONS = [
  "overview",
  "deployments",
  "logs",
  "metrics",
  "configure",
] as const;
export type ServiceSection = (typeof SERVICE_SECTIONS)[number];

export const CONFIGURE_SECTIONS = [
  "source",
  "variables",
  "networking",
  "storage",
  "runtime",
] as const;
export type ConfigureSection = (typeof CONFIGURE_SECTIONS)[number];

export function normalizeServiceSection(value?: string): ServiceSection {
  return (SERVICE_SECTIONS as readonly string[]).includes(value ?? "")
    ? (value as ServiceSection)
    : "overview";
}

export function normalizeConfigureSection(value?: string): ConfigureSection {
  return (CONFIGURE_SECTIONS as readonly string[]).includes(value ?? "")
    ? (value as ConfigureSection)
    : "variables";
}
