import { Badge } from '@/components/ui/badge'
import { useT } from '@/lib/i18n'
import type { Key } from '@/lib/i18n'

// Status badge of a plugin (ADR-0062). The text label is always present (the
// status is never conveyed by color alone) and is translated in all three
// locales; unknown future values fall back to the raw status.
type StatusStyle = {
  key: Key
  variant: 'default' | 'secondary' | 'destructive' | 'outline'
  className?: string
}

const STATUS_STYLES: Record<string, StatusStyle> = {
  running: {
    key: 'plugins.status.running',
    variant: 'default',
    className: 'border-transparent bg-emerald-700 text-white',
  },
  stopped: {
    key: 'plugins.status.stopped',
    variant: 'secondary',
  },
  disabled: {
    key: 'plugins.status.disabled',
    variant: 'secondary',
  },
  error: {
    key: 'plugins.status.error',
    variant: 'destructive',
  },
  discovered: {
    key: 'plugins.status.discovered',
    variant: 'outline',
  },
  invalid: {
    key: 'plugins.status.invalid',
    variant: 'destructive',
  },
  integrity_failed: {
    key: 'plugins.status.integrity_failed',
    variant: 'destructive',
  },
  missing: {
    key: 'plugins.status.missing',
    variant: 'outline',
    className: 'border-amber-500/60 text-amber-700 dark:text-amber-400',
  },
}

export function PluginStatusBadge({ status }: { status: string }) {
  const t = useT()
  const style = STATUS_STYLES[status]
  const label = style ? t(style.key) : status
  return (
    <Badge
      variant={style?.variant ?? 'secondary'}
      className={style?.className}
      data-testid={`plugin-status-${status}`}
    >
      {label}
    </Badge>
  )
}
