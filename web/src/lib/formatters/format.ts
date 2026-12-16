export function formatNumber(value: number): string {
  return new Intl.NumberFormat(undefined).format(value);
}

export function formatTime(date: Date): string {
  return new Intl.DateTimeFormat(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(date);
}
