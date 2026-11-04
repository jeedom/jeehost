export const dateFormatter = new Intl.DateTimeFormat('fr-FR', {year:'numeric',month:'numeric',day:'numeric',hour:'numeric',minute:'numeric',second:'numeric'});
export const logTimeFormatter = new Intl.DateTimeFormat('fr-FR', {hour:'numeric',minute:'numeric',second:'numeric'});
export const numberFormatters = [0,1,2].map(digits => new Intl.NumberFormat('fr-FR', {maximumFractionDigits:digits}));
export const date = (value: string | number | Date) => { const time = new Date(value); return Number.isNaN(time.getTime()) ? 'Invalid Date' : dateFormatter.format(time); };
export const number = (value: number, digits = 1) => numberFormatters[digits].format(value);
export function memorySize(bytes: number) {
  return bytes >= 1024 ** 3 ? number(bytes / 1024 ** 3, 2) + ' Gio' : number(bytes / 1024 ** 2) + ' Mio';
}
export function trafficRate(bytesPerSecond: number | null | undefined) {
  if (bytesPerSecond == null || !Number.isFinite(bytesPerSecond) || bytesPerSecond < 0) return 'Indisponible';
  const bits = bytesPerSecond * 8;
  if (bits >= 1e9) return number(bits / 1e9) + ' Gbit/s';
  if (bits >= 1e6) return number(bits / 1e6) + ' Mbit/s';
  if (bits >= 1e3) return number(bits / 1e3) + ' kbit/s';
  return number(bits,0) + ' bit/s';
}

export const isFiniteNumber = (value: unknown): value is number => Number.isFinite(value);
