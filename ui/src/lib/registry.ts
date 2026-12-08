import { api } from "./api";

export interface RegistryConfig {
  id?: string;
  name?: string;
  provider?: "generic" | "ecr" | "acr";
  authMode?: string;
  awsRegion?: string;
  roleArn?: string;
  externalId?: string;
  clientId?: string;
  credentials?: Record<string, string>;
  enabled: boolean;
  url: string;
  username?: string;
  authSecretRef?: string;
  credentialRef?: string;
  credentialExpiresAt?: string;
  environments?: string[];
  /** Disable TLS verification for Kargo Warehouse subscriptions — plain-HTTP
   *  registries only (e.g. the local kind registry). MUST round-trip through
   *  the form: the PUT replaces the whole config, so omitting it here would
   *  silently wipe the flag on every save. */
  insecure?: boolean;
}

export interface RegistryConfigResponse {
  configured: boolean;
  config: RegistryConfig;
}

export function fetchRegistryConfig(): Promise<RegistryConfigResponse> {
  return api.get<RegistryConfigResponse>("/registry/config");
}

export function updateRegistryConfig(
  config: RegistryConfig,
): Promise<RegistryConfigResponse> {
  return api.put<RegistryConfigResponse>("/registry/config", config);
}

export interface RegistryListResponse {
  warnings?: string[];
  registries: RegistryConfig[];
}
export function fetchRegistries(): Promise<RegistryListResponse> {
  return api.get<RegistryListResponse>("/registries");
}
export function updateRegistries(
  registries: RegistryConfig[],
): Promise<RegistryListResponse> {
  return api.put<RegistryListResponse>("/registries", { registries });
}
