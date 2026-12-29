export type RouteSummary = {
  id: number
  name: string
  continent: string
  description: string
  totalDistanceKm: number
}

export type RouteDetail = RouteSummary & {
  pathGeoJson: unknown
}

export type UserRoute = {
  id: number
  routeId: number
  status: string
  distanceWalkedKm: number
  startedAt: string
  completedAt?: string
  lastSyncAt?: string
}

export type SelectResponse = {
  userRoute?: UserRoute
  activeRouteId?: number
  error?: string
}

export type ProgressDay = {
  date: string
  steps: number
  distanceKm: number
}

export type RouteProgressData = {
  available: boolean
  reason?: string
  message?: string
  detail?: string
  linkLabel?: string
  linkUrl?: string
  route?: RouteSummary
  userRoute?: UserRoute
  totalDistanceKm: number
  distanceWalkedKm: number
  remainingDistanceKm: number
  progressPercent: number
  totalSteps: number
  startDate?: string
  endDate?: string
  days?: ProgressDay[]
}

export const ROUTES_ENDPOINT = '/api/routes'

export const CONTINENT_LABELS: Record<string, string> = {
  Africa: 'África',
  Asia: 'Asia',
  Europe: 'Europa',
  'North America': 'América del Norte',
  Oceania: 'Oceanía',
}

export const distanceFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 2,
})
export const integerFormat = new Intl.NumberFormat('es-ES')
export const percentFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 0,
})

export function continentLabel(continent: string): string {
  return CONTINENT_LABELS[continent] ?? continent
}

// Google Health agrupa los pasos por día natural, así que las consultas se
// hacen con la fecha civil del navegador y no con la del servidor.
export function localToday(): string {
  const now = new Date()
  const month = String(now.getMonth() + 1).padStart(2, '0')
  const day = String(now.getDate()).padStart(2, '0')
  return `${now.getFullYear()}-${month}-${day}`
}

export async function readErrorMessage(response: Response): Promise<string> {
  try {
    const data = (await response.json()) as { error?: string }
    if (data.error) return data.error
  } catch {
    // El cuerpo no era JSON; se usa el mensaje de respaldo.
  }

  return `El servidor respondió ${response.status}.`
}

export async function fetchRoutes(
  signal?: AbortSignal,
): Promise<RouteSummary[]> {
  const response = await fetch(ROUTES_ENDPOINT, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
    signal,
  })

  if (!response.ok) {
    throw new Error(await readErrorMessage(response))
  }

  const data = (await response.json()) as { routes?: RouteSummary[] }
  return data.routes ?? []
}

export async function fetchRouteDetail(
  id: number,
  signal?: AbortSignal,
): Promise<RouteDetail> {
  const response = await fetch(`${ROUTES_ENDPOINT}/${id}`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
    signal,
  })

  if (!response.ok) {
    throw new Error(await readErrorMessage(response))
  }

  const data = (await response.json()) as { route?: RouteDetail }
  if (!data.route) {
    throw new Error('La ruta no tiene detalle disponible.')
  }
  return data.route
}

export async function fetchRouteProgress(
  signal?: AbortSignal,
): Promise<RouteProgressData> {
  const response = await fetch(
    `${ROUTES_ENDPOINT}/progress?today=${localToday()}`,
    {
      credentials: 'include',
      headers: { Accept: 'application/json' },
      signal,
    },
  )

  if (!response.ok) {
    throw new Error(await readErrorMessage(response))
  }

  return (await response.json()) as RouteProgressData
}

export async function selectRoute(
  id: number,
): Promise<{ status: number; data: SelectResponse | null }> {
  const response = await fetch(`${ROUTES_ENDPOINT}/${id}/select`, {
    method: 'POST',
    credentials: 'include',
    headers: { Accept: 'application/json' },
  })

  const data = (await response
    .json()
    .catch(() => null)) as SelectResponse | null
  return { status: response.status, data }
}
