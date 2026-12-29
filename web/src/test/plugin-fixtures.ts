import type {
  PluginConfigField,
  PluginDetail,
  PluginPermission,
  PluginSummary,
} from '@/lib/api'
import type { RestartFlowOptions } from '@/lib/use-restart-flow'

// Shared fixtures of the plugin management tests (ADR-0062). Centralized so the
// detail screen and the config form tests do not repeat the same factories.

export function pluginPermission(
  over: Partial<PluginPermission> = {},
): PluginPermission {
  return {
    name: 'secrets',
    description: 'Receive secret config values.',
    granted: true,
    ...over,
  }
}

export function pluginField(
  over: Partial<PluginConfigField> = {},
): PluginConfigField {
  return {
    name: 'token',
    label: 'Token',
    type: 'secret',
    required: false,
    defined: false,
    ...over,
  }
}

export function pluginSummary(
  over: Partial<PluginSummary> = {},
): PluginSummary {
  return {
    id: 'acme',
    name: 'Acme',
    description: 'Acme provider plugin.',
    version: '1.0.0',
    protocol: 1,
    builtin: false,
    installed: true,
    enabled: true,
    status: 'running',
    configured: false,
    restarts: 0,
    capabilities: [],
    permissions: [],
    ...over,
  }
}

export function pluginDetail(over: Partial<PluginDetail> = {}): PluginDetail {
  return {
    ...pluginSummary(),
    config_fields: [],
    restart_required: false,
    ...over,
  }
}

// Fast restart-flow options for screen tests: no real interval waits and a
// short timeout so the boot_id polling resolves on the mocked probes instantly.
export const fastRestartFlowOptions: RestartFlowOptions = {
  intervalMs: 0,
  timeoutMs: 2_000,
  sleep: async () => {},
}
