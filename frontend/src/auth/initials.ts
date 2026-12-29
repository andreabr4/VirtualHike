export function initials(name: string, email: string): string {
  const source = name.trim() || email.trim()
  if (!source) return 'VH'

  return source
    .split(/\s+/)
    .slice(0, 2)
    .map((part) => part.charAt(0).toUpperCase())
    .join('')
}
