export function annualLevelDateFormatter(locale?: string): Intl.DateTimeFormat {
  // The annual assessment uses a fixed UTC+08:00 business timezone.
  return new Intl.DateTimeFormat(locale, {
    timeZone: 'Etc/GMT-8',
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
    timeZoneName: 'shortOffset',
  })
}
