import { useMemo, useState, type FormEvent } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Eye, EyeOff } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { FormSaveFooter } from '@/components/query-states'
import { useT } from '@/lib/i18n'
import { useUnsavedGuard } from '@/lib/use-unsaved-guard'
import { ApiError } from '@/lib/api'

// SchemaConfigForm is the shared engine behind IntegrationForm (ADR-0023) and
// PluginConfigForm (ADR-0062): a form generated from a field schema, with the
// `secret` show/hide widget, partial PUT semantics (`null` on Clear, untouched
// fields absent), source captions, env-override warning and the unsaved guard.
// Both contracts are mapped into this canonical field shape by their wrappers,
// so the widgets and accessibility behavior stay in one place (and do not
// drift apart).

export type SchemaConfigFieldType =
  'text' | 'secret' | 'bool' | 'number' | 'select' | 'multi'

export interface SchemaConfigFieldOption {
  value: string
  label: string
}

export interface SchemaConfigField {
  name: string
  label: string
  type: SchemaConfigFieldType
  required: boolean
  help?: string
  placeholder?: string
  options?: SchemaConfigFieldOption[]
  defined: boolean
  value?: string | null
  source?: 'env' | 'database'
  overridden?: boolean
}

export interface SchemaConfigFormLabels {
  savedMessage: string
  selectPlaceholder: string
  showField: (name: string) => string
  hideField: (name: string) => string
}

export interface SchemaConfigFormProps {
  fields: SchemaConfigField[]
  save: (values: Record<string, string | null>) => Promise<SchemaConfigField[]>
  sourceCaption: (field: SchemaConfigField) => string | null
  overriddenMessage: (field: SchemaConfigField) => string | null
  overriddenTestIdPrefix: string
  labels: SchemaConfigFormLabels
  // IntegrationForm sends every non-empty field (legacy behavior); the plugin
  // form sends only fields whose draft differs from the initial value.
  diffOnly?: boolean
  errorMessage?: (error: unknown) => string | null
}

interface EstadoCampo {
  valor: string
  limpar: boolean
}

function estadoInicial(campo: SchemaConfigField): EstadoCampo {
  if (campo.type === 'secret') {
    return { valor: '', limpar: false }
  }
  if (campo.type === 'bool') {
    return {
      valor: campo.value === 'true' ? 'true' : 'false',
      limpar: false,
    }
  }
  return { valor: campo.value ?? '', limpar: false }
}

export function SchemaConfigForm({
  fields: camposIniciais,
  save,
  sourceCaption,
  overriddenMessage,
  overriddenTestIdPrefix,
  labels,
  diffOnly = false,
  errorMessage,
}: SchemaConfigFormProps) {
  // Own state seeded from the prop and reseeded from the save echo without
  // unmounting: the success message must survive the parent refetch and a
  // secret must never be rehydrated from the response.
  const [campos, setCampos] = useState(camposIniciais)
  const [estados, setEstados] = useState<Record<string, EstadoCampo>>(() =>
    Object.fromEntries(camposIniciais.map((c) => [c.name, estadoInicial(c)])),
  )

  const sujo = useMemo(
    () =>
      campos.some((campo) => {
        const atual = estados[campo.name]
        if (!atual) return false
        return atual.limpar || atual.valor !== estadoInicial(campo).valor
      }),
    [campos, estados],
  )
  const guardaSaida = useUnsavedGuard(sujo)

  const mutation = useMutation({
    mutationFn: save,
    onSuccess: (novosCampos) => {
      setCampos(novosCampos)
      setEstados(
        Object.fromEntries(novosCampos.map((c) => [c.name, estadoInicial(c)])),
      )
    },
  })

  function atualizar(name: string, valor: string) {
    setEstados((prev) => ({ ...prev, [name]: { valor, limpar: false } }))
  }

  function limpar(name: string) {
    setEstados((prev) => ({ ...prev, [name]: { valor: '', limpar: true } }))
  }

  function onSubmit(e: FormEvent) {
    e.preventDefault()
    const values: Record<string, string | null> = {}
    for (const campo of campos) {
      const estado = estados[campo.name]
      if (!estado) continue
      if (estado.limpar) {
        values[campo.name] = null
        continue
      }
      if (diffOnly) {
        if (estado.valor !== estadoInicial(campo).valor) {
          values[campo.name] = estado.valor
        }
      } else if (estado.valor.trim() !== '') {
        values[campo.name] = estado.valor
      }
    }
    // Nothing touched (empty `values`): the backend 422 adds nothing — there
    // is simply nothing to save.
    if (Object.keys(values).length === 0) {
      return
    }
    mutation.mutate(values)
  }

  const mensagemErro = mutation.isError
    ? errorMessage
      ? errorMessage(mutation.error)
      : mutation.error instanceof ApiError
        ? mutation.error.message
        : null
    : null

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-5">
      {guardaSaida}
      {campos.map((campo) => (
        <CampoFormulario
          key={campo.name}
          campo={campo}
          estado={estados[campo.name]}
          onChange={(valor) => atualizar(campo.name, valor)}
          onClear={() => limpar(campo.name)}
          disabled={mutation.isPending}
          sourceCaption={sourceCaption}
          overriddenMessage={overriddenMessage}
          overriddenTestIdPrefix={overriddenTestIdPrefix}
          labels={labels}
        />
      ))}

      <FormSaveFooter
        erro={mensagemErro}
        sucesso={mutation.isSuccess}
        mensagemSucesso={labels.savedMessage}
        salvando={mutation.isPending}
        desabilitado={!sujo}
      />
    </form>
  )
}

function CampoFormulario({
  campo,
  estado,
  onChange,
  onClear,
  disabled,
  sourceCaption,
  overriddenMessage,
  overriddenTestIdPrefix,
  labels,
}: {
  campo: SchemaConfigField
  estado: EstadoCampo | undefined
  onChange: (valor: string) => void
  onClear: () => void
  disabled: boolean
  sourceCaption: (field: SchemaConfigField) => string | null
  overriddenMessage: (field: SchemaConfigField) => string | null
  overriddenTestIdPrefix: string
  labels: SchemaConfigFormLabels
}) {
  const t = useT()
  if (!estado) return null
  const legenda = sourceCaption(campo)
  const aviso = campo.overridden ? overriddenMessage(campo) : null
  const mostrarLimpar = campo.source === 'database'

  return (
    <div className="flex flex-col gap-1.5 text-sm">
      <span className="font-medium">
        {campo.label}
        {campo.required ? (
          <span aria-hidden className="text-destructive">
            {' '}
            *
          </span>
        ) : null}
      </span>

      <div className="flex items-center gap-2">
        <CampoControle
          campo={campo}
          estado={estado}
          onChange={onChange}
          disabled={disabled}
          labels={labels}
        />
      </div>

      {campo.help ? (
        <span className="text-xs text-muted-foreground">{campo.help}</span>
      ) : null}

      {aviso ? (
        <span
          data-testid={`${overriddenTestIdPrefix}-${campo.name}`}
          className="rounded-md border border-amber-500/40 bg-amber-500/10 px-2 py-1 text-xs text-amber-700 dark:text-amber-400"
        >
          {aviso}
        </span>
      ) : null}

      {legenda ? (
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">{legenda}</span>
          {mostrarLimpar ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClear}
              disabled={disabled}
            >
              {t('common.action.clear')}
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

function CampoControle({
  campo,
  estado,
  onChange,
  disabled,
  labels,
}: {
  campo: SchemaConfigField
  estado: EstadoCampo
  onChange: (valor: string) => void
  disabled: boolean
  labels: SchemaConfigFormLabels
}) {
  if (campo.type === 'secret') {
    return (
      <CampoSegredo
        campo={campo}
        estado={estado}
        onChange={onChange}
        disabled={disabled}
        labels={labels}
      />
    )
  }

  if (campo.type === 'bool') {
    return (
      <Switch
        checked={estado.valor === 'true'}
        onCheckedChange={(checked) => onChange(checked ? 'true' : 'false')}
        aria-label={campo.label}
        disabled={disabled}
        className="data-unchecked:bg-foreground/35"
      />
    )
  }

  if (campo.type === 'multi') {
    const marcados = new Set(
      (estado.valor ?? '')
        .split(',')
        .map((v) => v.trim())
        .filter(Boolean),
    )
    const alternar = (valor: string, ligado: boolean) => {
      if (ligado) marcados.add(valor)
      else marcados.delete(valor)
      const ordem = (campo.options ?? []).map((o) => o.value)
      onChange(
        ordem
          .filter((v) => marcados.has(v))
          .concat([...marcados].filter((v) => !ordem.includes(v)))
          .join(','),
      )
    }
    return (
      <div
        className="flex flex-col gap-1.5"
        role="group"
        aria-label={campo.label}
      >
        {(campo.options ?? []).map((op) => (
          <label key={op.value} className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 accent-foreground"
              checked={marcados.has(op.value)}
              onChange={(e) => alternar(op.value, e.target.checked)}
              disabled={disabled}
            />
            {op.label}
          </label>
        ))}
      </div>
    )
  }

  if (campo.type === 'select') {
    return (
      <Select
        value={estado.valor}
        onChange={(e) => onChange(e.target.value)}
        aria-label={campo.label}
        aria-required={campo.required}
        disabled={disabled}
      >
        <option value="">{labels.selectPlaceholder}</option>
        {(campo.options ?? []).map((op) => (
          <option key={op.value} value={op.value}>
            {op.label}
          </option>
        ))}
      </Select>
    )
  }

  return (
    <Input
      type={campo.type === 'number' ? 'number' : 'text'}
      value={estado.valor}
      onChange={(e) => onChange(e.target.value)}
      placeholder={campo.placeholder}
      aria-label={campo.label}
      aria-required={campo.required}
      disabled={disabled}
    />
  )
}

// CampoSegredo NEVER pre-fills (even with defined:true — the API never
// returns the value of a secret field). The placeholder signals "there is an
// effective, masked value" without revealing anything.
function CampoSegredo({
  campo,
  estado,
  onChange,
  disabled,
  labels,
}: {
  campo: SchemaConfigField
  estado: EstadoCampo
  onChange: (valor: string) => void
  disabled: boolean
  labels: SchemaConfigFormLabels
}) {
  const [mostrar, setMostrar] = useState(false)

  return (
    <>
      <Input
        type={mostrar ? 'text' : 'password'}
        value={estado.valor}
        onChange={(e) => onChange(e.target.value)}
        placeholder={
          campo.placeholder ?? (campo.defined ? '••••••••' : undefined)
        }
        aria-label={campo.label}
        aria-required={campo.required}
        disabled={disabled}
        autoComplete="off"
      />
      <Button
        type="button"
        variant="outline"
        size="icon"
        onClick={() => setMostrar((v) => !v)}
        aria-label={
          mostrar
            ? labels.hideField(campo.label)
            : labels.showField(campo.label)
        }
        disabled={disabled}
      >
        {mostrar ? (
          <EyeOff className="size-4" aria-hidden />
        ) : (
          <Eye className="size-4" aria-hidden />
        )}
      </Button>
    </>
  )
}
