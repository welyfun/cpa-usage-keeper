import { useEffect, useRef, useState } from 'react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { IconChevronRight, IconTimer } from '@/components/ui/icons'
import { Modal } from '@/components/ui/Modal'
import { PortalTooltip, usePortalTooltip, useTooltipDismiss } from '@/components/ui/PortalTooltip'
import type { CredentialCooldown } from '@/lib/types'
import { formatCredentialTimestamp, type CredentialRow } from './credentialViewModels'
import styles from './CredentialSections.module.scss'

function countdown(entry: CredentialCooldown, now: number) {
  const seconds = Math.ceil((Date.parse(entry.retry_at) - now) / 1000)
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map(value => String(value).padStart(2, '0')).join(':')
}

function reasonLabel(entry: CredentialCooldown, t: TFunction) {
  return t(`usage_stats.credentials_cooldown_reasons.${entry.reason}`, {
    defaultValue: t('usage_stats.credentials_cooldown_reasons.unknown'),
  })
}

function diagnostics(entry: CredentialCooldown, t: TFunction) {
  return [
    entry.http_status && `HTTP ${entry.http_status}`,
    entry.backoff_level != null && t('usage_stats.credentials_cooldown_backoff', { level: entry.backoff_level }),
  ].filter(Boolean).join(' · ')
}

export function CredentialCooldowns({ row }: { row: CredentialRow }) {
  const { identity } = row
  if (identity.disabled || identity.is_deleted) return null
  const entries: CredentialCooldown[] = identity.cooldowns ?? (identity.cooldown_until
    ? [{ scope: 'credential', reason: 'unknown', retry_at: identity.cooldown_until }]
    : [])
  return entries.length ? <CooldownBadges entries={entries} name={row.displayName} /> : null
}

function CooldownBadges({ entries, name }: { entries: CredentialCooldown[]; name: string }) {
  const [now, setNow] = useState(Date.now)
  const credential = entries.find(item => item.scope === 'credential' && Date.parse(item.retry_at) > now)
  const models = entries.filter(item => item.scope === 'model' && Date.parse(item.retry_at) > now)
  const active = !!credential || models.length > 0

  // 同一张卡片的所有倒计时共用一个时钟，模型逐个到期时同步更新数量和详情。
  useEffect(() => {
    if (!active) return
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])

  if (!active) return null
  return <span className={styles.credentialIdentityBadges}>
    {credential && <CredentialCooldownBadge entry={credential} now={now} />}
    {models.length > 0 && <ModelCooldowns models={models} name={name} now={now} />}
  </span>
}

function CredentialCooldownBadge({ entry, now }: { entry: CredentialCooldown; now: number }) {
  const { t } = useTranslation()
  const anchorRef = useRef<HTMLButtonElement>(null)
  const { tooltip, showOnMouseEnter, hideOnMouseLeave, showOnFocus, hideOnBlur, dismiss } = usePortalTooltip({ trackAnchor: true })
  useTooltipDismiss({ open: tooltip !== null, dismiss, outsidePointer: { anchorRef, capture: false } })
  const label = t('usage_stats.credentials_cooldown')
  const duration = countdown(entry, now)
  const reason = reasonLabel(entry, t)
  const retry = `${t('usage_stats.credentials_error_next_retry')} ${formatCredentialTimestamp(entry.retry_at)}`
  const lines = [reason, diagnostics(entry, t), retry].filter(Boolean)
  return <>
    <button type="button" ref={anchorRef} className={styles.credentialCooldownBadge}
      aria-label={`${label} ${duration} · ${lines.join(' · ')}`} data-credential-cooldown={entry.retry_at}
      onMouseEnter={event => showOnMouseEnter(lines, event.currentTarget)}
      onMouseLeave={event => hideOnMouseLeave(event.currentTarget)}
      onFocus={event => showOnFocus(lines, event.currentTarget)}
      onBlur={event => hideOnBlur(event.currentTarget)}
      onClick={event => showOnFocus(lines, event.currentTarget)}
    >
      <IconTimer size={12} aria-hidden="true" /><span>{label} {duration}</span><span>{reason}</span>
    </button>
    <PortalTooltip tooltip={tooltip && { ...tooltip, lines }} />
  </>
}

function ModelCooldowns({ models, name, now }: { models: CredentialCooldown[]; name: string; now: number }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const label = t('usage_stats.credentials_model_cooldowns', { count: models.length })
  return <>
    <button type="button" aria-haspopup="dialog" aria-expanded={open} data-model-cooldowns={models.length}
      className={`${styles.credentialCooldownBadge} ${styles.modelCooldownBadge}`} onClick={() => setOpen(true)}>
      {label}<IconChevronRight size={12} aria-hidden="true" />
    </button>
    <Modal open={open} onClose={() => setOpen(false)} width={620} title={label} bodyPadding="compact">
      {open && <>
        <div className={styles.cooldownAccount}>{name}</div>
        <table className={styles.cooldownTable}>
          <thead><tr>
            <th scope="col">{t('usage_stats.credentials_models_model')}</th>
            <th scope="col">{t('usage_stats.credentials_cooldown_reason')}</th>
            <th scope="col">{t('usage_stats.credentials_cooldown_remaining')}</th>
          </tr></thead>
          <tbody>{models.map(model => {
            const extra = diagnostics(model, t)
            return <tr key={model.model_key}>
              <th scope="row">{model.model_key}</th>
              <td>{reasonLabel(model, t)}{extra && <small>{extra}</small>}</td>
              <td>
                <strong>{countdown(model, now)}</strong>
                <time dateTime={model.retry_at}>{formatCredentialTimestamp(model.retry_at)}</time>
              </td>
            </tr>
          })}</tbody>
        </table>
      </>}
    </Modal>
  </>
}
