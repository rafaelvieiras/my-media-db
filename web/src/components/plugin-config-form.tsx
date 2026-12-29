import { useQueryClient } from '@tanstack/react-query'
import {
  SchemaConfigForm,
  type SchemaConfigField,
} from '@/components/schema-config-form'
import { useT } from '@/lib/i18n'
import { putPluginConfig, type PluginConfigField } from '@/lib/api'

// PluginConfigForm: schema-driven form of ONE installed plugin (ADR-0062).
// Same shared engine as IntegrationForm (partial PUT with `null` on Clear,
// `secret` never rehydrated, env/database captions and unsaved guard), over
// the plugin field vocabulary (`name`/`type`/`options`/`source`).
function paraCampoFormulario(campo: PluginConfigField): SchemaConfigField {
  return {
    name: campo.name,
    label: campo.label,
    type: campo.type,
    required: campo.required,
    help: campo.help,
    placeholder: campo.placeholder,
    options: campo.options?.map((o) => ({ value: o.value, label: o.label })),
    defined: campo.defined,
    value: campo.value,
    source: campo.source,
    overridden: campo.overridden_by_env,
  }
}

export interface PluginConfigFormProps {
  id: string
  fields: PluginConfigField[]
}

export function PluginConfigForm({
  id,
  fields: camposIniciais,
}: PluginConfigFormProps) {
  const t = useT()
  const queryClient = useQueryClient()

  return (
    <SchemaConfigForm
      diffOnly
      fields={camposIniciais.map(paraCampoFormulario)}
      errorMessage={(err) => (err instanceof Error ? err.message : null)}
      labels={{
        savedMessage: t('plugins.config.savedLive'),
        selectPlaceholder: t('plugins.config.selectPlaceholder'),
        showField: (name) => t('plugins.config.showField', { name }),
        hideField: (name) => t('plugins.config.hideField', { name }),
      }}
      sourceCaption={(campo) => {
        if (campo.source === 'database') {
          return t('plugins.config.setInPanel')
        }
        if (campo.source === 'env') {
          return t('plugins.config.setByEnv')
        }
        return null
      }}
      overriddenMessage={() => t('plugins.config.ignoredByEnv')}
      overriddenTestIdPrefix="plugin-overridden"
      save={async (values) => {
        const detail = await putPluginConfig(id, values)
        queryClient.setQueryData(['plugins', id], detail)
        void queryClient.invalidateQueries({ queryKey: ['plugins'] })
        return detail.config_fields.map(paraCampoFormulario)
      }}
    />
  )
}
