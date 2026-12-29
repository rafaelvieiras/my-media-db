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

interface FieldState {
  value: string
  clear: boolean
}

function initialState(field: SchemaConfigField): FieldState {
  if (field.type === 'secret') {
    return { value: '', clear: false }
  }
  if (field.type === 'bool') {
    return {
      value: field.value === 'true' ? 'true' : 'false',
      clear: false,
    }
  }
  return { value: field.value ?? '', clear: false }
}

export function SchemaConfigForm({
  fields: initialFields,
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
  const [fields, setFields] = useState(initialFields)
  const [states, setStates] = useState<Record<string, FieldState>>(() =>
    Object.fromEntries(initialFields.map((f) => [f.name, initialState(f)])),
  )

  const dirty = useMemo(
    () =>
      fields.some((field) => {
        const current = states[field.name]
        if (!current) return false
        return current.clear || current.value !== initialState(field).value
      }),
    [fields, states],
  )
  const leaveGuard = useUnsavedGuard(dirty)

  const mutation = useMutation({
    mutationFn: save,
    onSuccess: (nextFields) => {
      setFields(nextFields)
      setStates(
        Object.fromEntries(nextFields.map((f) => [f.name, initialState(f)])),
      )
    },
  })

  function updateField(name: string, value: string) {
    setStates((prev) => ({ ...prev, [name]: { value, clear: false } }))
  }

  function clearField(name: string) {
    setStates((prev) => ({ ...prev, [name]: { value: '', clear: true } }))
  }

  function onSubmit(e: FormEvent) {
    e.preventDefault()
    const values: Record<string, string | null> = {}
    for (const field of fields) {
      const state = states[field.name]
      if (!state) continue
      if (state.clear) {
        values[field.name] = null
        continue
      }
      if (diffOnly) {
        if (state.value !== initialState(field).value) {
          values[field.name] = state.value
        }
      } else if (state.value.trim() !== '') {
        values[field.name] = state.value
      }
    }
    // Nothing touched (empty `values`): the backend 422 adds nothing — there
    // is simply nothing to save.
    if (Object.keys(values).length === 0) {
      return
    }
    mutation.mutate(values)
  }

  const inlineError = mutation.isError
    ? errorMessage
      ? errorMessage(mutation.error)
      : mutation.error instanceof ApiError
        ? mutation.error.message
        : null
    : null

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-5">
      {leaveGuard}
      {fields.map((field) => (
        <FieldEditor
          key={field.name}
          field={field}
          state={states[field.name]}
          onChange={(value) => updateField(field.name, value)}
          onClear={() => clearField(field.name)}
          disabled={mutation.isPending}
          sourceCaption={sourceCaption}
          overriddenMessage={overriddenMessage}
          overriddenTestIdPrefix={overriddenTestIdPrefix}
          labels={labels}
        />
      ))}

      <FormSaveFooter
        erro={inlineError}
        sucesso={mutation.isSuccess}
        mensagemSucesso={labels.savedMessage}
        salvando={mutation.isPending}
        desabilitado={!dirty}
      />
    </form>
  )
}

function FieldEditor({
  field,
  state,
  onChange,
  onClear,
  disabled,
  sourceCaption,
  overriddenMessage,
  overriddenTestIdPrefix,
  labels,
}: {
  field: SchemaConfigField
  state: FieldState | undefined
  onChange: (value: string) => void
  onClear: () => void
  disabled: boolean
  sourceCaption: (field: SchemaConfigField) => string | null
  overriddenMessage: (field: SchemaConfigField) => string | null
  overriddenTestIdPrefix: string
  labels: SchemaConfigFormLabels
}) {
  const t = useT()
  if (!state) return null
  const caption = sourceCaption(field)
  const warning = field.overridden ? overriddenMessage(field) : null
  const showClear = field.source === 'database'

  return (
    <div className="flex flex-col gap-1.5 text-sm">
      <span className="font-medium">
        {field.label}
        {field.required ? (
          <span aria-hidden className="text-destructive">
            {' '}
            *
          </span>
        ) : null}
      </span>

      <div className="flex items-center gap-2">
        <FieldControl
          field={field}
          state={state}
          onChange={onChange}
          disabled={disabled}
          labels={labels}
        />
      </div>

      {field.help ? (
        <span className="text-xs text-muted-foreground">{field.help}</span>
      ) : null}

      {warning ? (
        <span
          data-testid={`${overriddenTestIdPrefix}-${field.name}`}
          className="rounded-md border border-amber-500/40 bg-amber-500/10 px-2 py-1 text-xs text-amber-700 dark:text-amber-400"
        >
          {warning}
        </span>
      ) : null}

      {caption ? (
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">{caption}</span>
          {showClear ? (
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

function FieldControl({
  field,
  state,
  onChange,
  disabled,
  labels,
}: {
  field: SchemaConfigField
  state: FieldState
  onChange: (value: string) => void
  disabled: boolean
  labels: SchemaConfigFormLabels
}) {
  if (field.type === 'secret') {
    return (
      <SecretField
        field={field}
        state={state}
        onChange={onChange}
        disabled={disabled}
        labels={labels}
      />
    )
  }

  if (field.type === 'bool') {
    return (
      <Switch
        checked={state.value === 'true'}
        onCheckedChange={(checked) => onChange(checked ? 'true' : 'false')}
        aria-label={field.label}
        disabled={disabled}
        className="data-unchecked:bg-foreground/35"
      />
    )
  }

  if (field.type === 'multi') {
    const selected = new Set(
      (state.value ?? '')
        .split(',')
        .map((v) => v.trim())
        .filter(Boolean),
    )
    const toggle = (value: string, checked: boolean) => {
      if (checked) selected.add(value)
      else selected.delete(value)
      const order = (field.options ?? []).map((o) => o.value)
      onChange(
        order
          .filter((v) => selected.has(v))
          .concat([...selected].filter((v) => !order.includes(v)))
          .join(','),
      )
    }
    return (
      <div
        className="flex flex-col gap-1.5"
        role="group"
        aria-label={field.label}
      >
        {(field.options ?? []).map((option) => (
          <label key={option.value} className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 accent-foreground"
              checked={selected.has(option.value)}
              onChange={(e) => toggle(option.value, e.target.checked)}
              disabled={disabled}
            />
            {option.label}
          </label>
        ))}
      </div>
    )
  }

  if (field.type === 'select') {
    return (
      <Select
        value={state.value}
        onChange={(e) => onChange(e.target.value)}
        aria-label={field.label}
        aria-required={field.required}
        disabled={disabled}
      >
        <option value="">{labels.selectPlaceholder}</option>
        {(field.options ?? []).map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </Select>
    )
  }

  return (
    <Input
      type={field.type === 'number' ? 'number' : 'text'}
      value={state.value}
      onChange={(e) => onChange(e.target.value)}
      placeholder={field.placeholder}
      aria-label={field.label}
      aria-required={field.required}
      disabled={disabled}
    />
  )
}

// SecretField NEVER pre-fills (even with defined:true — the API never
// returns the value of a secret field). The placeholder signals "there is an
// effective, masked value" without revealing anything.
function SecretField({
  field,
  state,
  onChange,
  disabled,
  labels,
}: {
  field: SchemaConfigField
  state: FieldState
  onChange: (value: string) => void
  disabled: boolean
  labels: SchemaConfigFormLabels
}) {
  const [show, setShow] = useState(false)

  return (
    <>
      <Input
        type={show ? 'text' : 'password'}
        value={state.value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={
          field.placeholder ?? (field.defined ? '••••••••' : undefined)
        }
        aria-label={field.label}
        aria-required={field.required}
        disabled={disabled}
        autoComplete="off"
      />
      <Button
        type="button"
        variant="outline"
        size="icon"
        onClick={() => setShow((v) => !v)}
        aria-label={
          show ? labels.hideField(field.label) : labels.showField(field.label)
        }
        disabled={disabled}
      >
        {show ? (
          <EyeOff className="size-4" aria-hidden />
        ) : (
          <Eye className="size-4" aria-hidden />
        )}
      </Button>
    </>
  )
}
