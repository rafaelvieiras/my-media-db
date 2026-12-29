import { useQueryClient } from '@tanstack/react-query'
import {
  SchemaConfigForm,
  type SchemaConfigField,
} from '@/components/schema-config-form'
import { useT } from '@/lib/i18n'
import type { Translate } from '@/lib/i18n/types'
import { putIntegration, type IntegrationField } from '@/lib/api'

// IntegrationForm: form GENERATED FROM THE SCHEMA of ONE integration
// (`GET /integrations/{slug}`). The widgets, secret handling, partial PUT and
// unsaved guard live in the shared `SchemaConfigForm`; this wrapper maps the
// integration vocabulary (`nome`/`tipo`/`origem`/`valor`) and keeps the
// best-effort env-var hint map for the captions.

// ENV_VAR_HINTS is a best-effort map of env-var name per slug+field, used
// ONLY for the caption of `origem:"env"` (§2, item 3: "Set by the
// MYMEDIADB_TMDB_TOKEN environment variable..."). The contract
// (`IntegrationField`, openapi.yaml) DELIBERATELY does not return the name of the
// env var — only `origem`/`definido` — so this is a UI hint known
// today only for TMDB; any field outside this map (e.g. a future plugin
// integration) falls into the generic text below, it never invents a name. A decision
// made here (not in the spec/backend) because it is purely presentational.
const ENV_VAR_HINTS: Record<string, Record<string, string>> = {
  tmdb: { token: 'MYMEDIADB_TMDB_TOKEN', api_key: 'MYMEDIADB_TMDB_API_KEY' },
  tvdb: { api_key: 'MYMEDIADB_TTDB_API_KEY' },
  fanarttv: { api_key: 'MYMEDIADB_FANARTTV_API_KEY' },
  acoustid: { client_key: 'MYMEDIADB_ACOUSTID_CLIENT_KEY' },
}

// textoIgnorado is the warning shown when BOTH sources define the field and the
// environment wins (ADR-0056): the value the owner saves in the panel never takes effect,
// and silence here is what makes him doubt the whole screen. Same best-effort name map as
// the caption below.
function textoIgnorado(slug: string, nome: string, t: Translate): string {
  const envVar = ENV_VAR_HINTS[slug]?.[nome]
  return envVar
    ? t('settings.integration.ignoredByEnv', { variable: envVar })
    : t('settings.integration.ignoredByServerEnv')
}

function legendaOrigem(
  slug: string,
  nome: string,
  source: SchemaConfigField['source'],
  t: Translate,
): string | null {
  if (source === 'database') {
    return t('settings.integration.setInPanel')
  }
  if (source === 'env') {
    const envVar = ENV_VAR_HINTS[slug]?.[nome]
    return envVar
      ? t('settings.integration.setByEnv', { variable: envVar })
      : t('settings.integration.setByServerEnv')
  }
  return null
}

function paraCampoFormulario(campo: IntegrationField): SchemaConfigField {
  return {
    name: campo.nome,
    label: campo.label,
    type: campo.tipo,
    required: campo.obrigatorio,
    help: campo.ajuda,
    placeholder: campo.placeholder,
    options: campo.opcoes?.map((o) => ({ value: o.valor, label: o.label })),
    defined: campo.definido,
    value: campo.valor,
    source:
      campo.origem === 'banco'
        ? 'database'
        : campo.origem === 'env'
          ? 'env'
          : undefined,
    overridden: campo.sobrescrito_pelo_ambiente,
  }
}

export interface IntegrationFormProps {
  slug: string
  campos: IntegrationField[]
}

export function IntegrationForm({
  slug,
  campos: camposIniciais,
}: IntegrationFormProps) {
  const t = useT()
  const queryClient = useQueryClient()

  return (
    <SchemaConfigForm
      fields={camposIniciais.map(paraCampoFormulario)}
      labels={{
        savedMessage: t('settings.integration.savedLive'),
        selectPlaceholder: t('settings.integration.selectPlaceholder'),
        showField: (name) => t('settings.integration.showField', { name }),
        hideField: (name) => t('settings.integration.hideField', { name }),
      }}
      sourceCaption={(campo) =>
        legendaOrigem(slug, campo.name, campo.source, t)
      }
      overriddenMessage={(campo) => textoIgnorado(slug, campo.name, t)}
      overriddenTestIdPrefix="integration-overridden"
      save={async (valores) => {
        const detalhe = await putIntegration(slug, valores)
        // Invalidates the list (`Configured` badge) for when the owner comes back to
        // `/dashboard/integrations`. The FORM ITSELF reseeds from the
        // echo of the PUT — never from the value of a secret field
        // (which the echo never carries either, same rule as the GET): each secret
        // field becomes empty/masked again, with `origem`/`definido` already
        // updated so that the caption and the "Clear" button reflect it right away.
        void queryClient.invalidateQueries({ queryKey: ['integrations'] })
        void queryClient.invalidateQueries({ queryKey: ['integrations', slug] })
        return detalhe.campos.map(paraCampoFormulario)
      }}
    />
  )
}
