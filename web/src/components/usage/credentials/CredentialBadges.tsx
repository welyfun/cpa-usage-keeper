import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CredentialCooldowns } from './CredentialCooldowns'
import { PortalTooltip, usePortalTooltip } from '@/components/ui/PortalTooltip'
import { formatCredentialTimestamp, type CredentialRow } from './credentialViewModels'
import { CredentialKimiSiteBadge, kimiCredentialSite } from './CredentialKimiSiteBadge'
import { CredentialSubscriptionBadge } from './CredentialSubscriptionBadge'
import { CredentialPriorityEditor } from './CredentialPriorityEditor'
import type { CredentialViewProps } from './credentialViewProps'
import styles from './CredentialSections.module.scss'

export function CredentialStatusLabel({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation()
  return <span className={styles.viewerMeta}>
    {t(disabled ? 'usage_stats.credentials_detail_disabled' : 'usage_stats.credentials_detail_enabled')}
  </span>
}

export function CredentialQuotaUpdated({ timestamp }: { timestamp?: string }) {
  const { t } = useTranslation()
  const time = formatCredentialTimestamp(timestamp)
  return time ? <span className={styles.viewerMeta}>{t('usage_stats.credentials_quota_updated')} {time}</span> : null
}

const CREDENTIAL_EXPIRY_TOOLTIP_SAFE_WIDTH = 300

export function useCredentialExpiryTooltip(rows: CredentialRow[]) {
  const { t } = useTranslation()
  const { tooltip, showOnMouseEnter, hideOnMouseLeave, showOnFocus, hideOnBlur } = usePortalTooltip({
    maxWidth: CREDENTIAL_EXPIRY_TOOLTIP_SAFE_WIDTH,
  })
  const hoverRowKeyRef = useRef<string | null>(null)
  const focusRowKeyRef = useRef<string | null>(null)
  const [activeRowKey, setActiveRowKey] = useState<string | null>(null)

  const activeExpiryRow = activeRowKey
    ? rows.find((row) => (row.identity.id || row.identity.identity) === activeRowKey)
    : undefined
  const activeExpiryTooltipText = activeExpiryRow?.expiresAtLabel
    ? t('usage_stats.credentials_expiry_tooltip', { value: activeExpiryRow.expiresAtLabel })
    : ''

  const badges = (row: CredentialRow, onSavePriority: CredentialViewProps['onSavePriority']) => {
    const rowKey = row.identity.id || row.identity.identity
    const cooldown = row.identity.cooldowns?.length || row.identity.cooldown_until
    const expiryTooltipText = row.expiresAtLabel
      ? t('usage_stats.credentials_expiry_tooltip', { value: row.expiresAtLabel })
      : ''

    return (cooldown || kimiCredentialSite(row.identity.type) || row.subscriptionBadge || row.remainingDaysLabel || row.priorityLabel || (onSavePriority && !row.identity.is_deleted) ? (
      <span className={styles.credentialIdentityBadges}>
        {cooldown && <CredentialCooldowns row={row} />}
        <CredentialKimiSiteBadge identityType={row.identity.type} />
        {row.subscriptionBadge && <CredentialSubscriptionBadge model={row.subscriptionBadge} />}
        {row.remainingDaysLabel && row.expiresAtLabel
          ? (
            <span
              className={styles.credentialRemainingDaysBadge}
              tabIndex={0}
              aria-label={`${row.remainingDaysLabel}; ${expiryTooltipText}`}
              onMouseEnter={(event) => {
                hoverRowKeyRef.current = rowKey
                setActiveRowKey(rowKey)
                showOnMouseEnter(expiryTooltipText, event.currentTarget)
              }}
              onMouseLeave={(event) => {
                if (hoverRowKeyRef.current === rowKey) {
                  hoverRowKeyRef.current = null
                }
                setActiveRowKey(hoverRowKeyRef.current ?? focusRowKeyRef.current)
                hideOnMouseLeave(event.currentTarget)
              }}
              onFocus={(event) => {
                focusRowKeyRef.current = rowKey
                setActiveRowKey(hoverRowKeyRef.current ?? rowKey)
                showOnFocus(expiryTooltipText, event.currentTarget)
              }}
              onBlur={(event) => {
                if (focusRowKeyRef.current === rowKey) {
                  focusRowKeyRef.current = null
                }
                setActiveRowKey(hoverRowKeyRef.current ?? focusRowKeyRef.current)
                hideOnBlur(event.currentTarget)
              }}
            >
              {row.remainingDaysLabel}
            </span>
          )
          : row.remainingDaysLabel && <span className={styles.credentialRemainingDaysBadge}>{row.remainingDaysLabel}</span>}
        <CredentialPriorityEditor
          priority={row.identity.priority}
          displayName={row.displayName}
          readOnly={row.identity.is_deleted}
          onSave={onSavePriority ? (priority) => onSavePriority(row.identity.id || row.identity.identity, row.identity.identity, priority) : undefined}
        />
      </span>
    ) : undefined)
  }

  const portal = (
    <PortalTooltip
      tooltip={activeExpiryTooltipText ? tooltip : null}
      className={styles.credentialExpiryTooltip}
    >
      {activeExpiryTooltipText}
    </PortalTooltip>
  )

  return { badges, portal }
}
