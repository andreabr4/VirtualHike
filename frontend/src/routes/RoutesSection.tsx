import { useEffect, useState } from 'react'
import { useAuth } from '../auth/context'
import { RoutePreview } from './RoutePreview'

type RouteSummary = {
  id: number
  name: string
  continent: string
  description: string
  totalDistanceKm: number
}

type RouteDetail = RouteSummary & {
  pathGeoJson: unknown
}

type UserRoute = {
  id: number
  routeId: number
  status: string
  distanceWalkedKm: number
  startedAt: string
}

type SelectResponse = {
  userRoute?: UserRoute
  activeRouteId?: number
  error?: string
}

type ProgressDay = {
  date: string
  steps: number
  distanceKm: number
}

type RouteProgressData = {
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

const ROUTES_ENDPOINT = '/api/routes'

const CONTINENT_LABELS: Record<string, string> = {
  Africa: 'África',
  Asia: 'Asia',
  Europe: 'Europa',
  'North America': 'América del Norte',
  Oceania: 'Oceanía',
}

const distanceFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 2,
})
const integerFormat = new Intl.NumberFormat('es-ES')
const percentFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 0,
})

function continentLabel(continent: string): string {
  return CONTINENT_LABELS[continent] ?? continent
}

// Google Health agrupa los pasos por día natural, así que el progreso se pide
// con la fecha civil del navegador y no con la del servidor.
function localToday(): string {
  const now = new Date()
  const month = String(now.getMonth() + 1).padStart(2, '0')
  const day = String(now.getDate()).padStart(2, '0')
  return `${now.getFullYear()}-${month}-${day}`
}

async function readErrorMessage(response: Response): Promise<string> {
  try {
    const data = (await response.json()) as { error?: string }
    if (data.error) return data.error
  } catch {
    // El cuerpo no era JSON; se usa el mensaje de respaldo.
  }

  return `El servidor respondió ${response.status}.`
}

async function fetchRoutes(signal?: AbortSignal): Promise<RouteSummary[]> {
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

async function fetchRouteDetail(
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

  const data = (await response.json()) as { route: RouteDetail }
  return data.route
}

async function fetchRouteProgress(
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

// Catálogo de rutas: permite comparar los cinco recorridos, ver una vista
// previa del trazado y marcar uno como ruta activa. El listado es público; la
// selección exige una sesión iniciada.
export function RoutesSection() {
  const { user, login } = useAuth()
  const [routes, setRoutes] = useState<RouteSummary[]>([])
  const [loadingList, setLoadingList] = useState(true)
  const [listError, setListError] = useState<string | null>(null)
  const [listReloadKey, setListReloadKey] = useState(0)

  const [selectedId, setSelectedId] = useState<number | null>(null)
  const [detail, setDetail] = useState<RouteDetail | null>(null)
  const [loadingDetail, setLoadingDetail] = useState(true)
  const [detailError, setDetailError] = useState<string | null>(null)
  const [detailReloadKey, setDetailReloadKey] = useState(0)

  const [activeRouteId, setActiveRouteId] = useState<number | null>(null)
  const [activeRouteStatus, setActiveRouteStatus] = useState<string | null>(
    null,
  )
  const [selectingId, setSelectingId] = useState<number | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  const [progress, setProgress] = useState<RouteProgressData | null>(null)
  const [loadingProgress, setLoadingProgress] = useState(true)
  const [progressError, setProgressError] = useState<string | null>(null)
  const [progressReloadKey, setProgressReloadKey] = useState(0)

  const userID = user?.id

  // El componente se monta de nuevo al cambiar de cuenta (ver App.tsx), de
  // modo que el estado de la ruta activa no se mezcla entre usuarios.

  useEffect(() => {
    if (!userID) return

    const controller = new AbortController()

    fetchRouteProgress(controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return
        setProgress(data)
        setProgressError(null)

        if (data.available && data.userRoute) {
          setActiveRouteId(data.userRoute.routeId)
          setActiveRouteStatus(data.userRoute.status)
        } else if (data.reason === 'no_active_route') {
          setActiveRouteId(null)
          setActiveRouteStatus(null)
        }
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudo cargar el progreso de la ruta', err)
        setProgress(null)
        setProgressError(
          err instanceof Error
            ? err.message
            : 'No se pudo cargar el progreso de la ruta.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingProgress(false)
      })

    return () => controller.abort()
  }, [userID, progressReloadKey])

  useEffect(() => {
    const controller = new AbortController()

    fetchRoutes(controller.signal)
      .then((available) => {
        if (controller.signal.aborted) return
        setRoutes(available)
        setListError(null)
        setSelectedId((current) => {
          if (current !== null && available.some((r) => r.id === current)) {
            return current
          }
          return available[0]?.id ?? null
        })
        if (available.length === 0) setLoadingDetail(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudieron cargar las rutas', err)
        setListError(
          err instanceof Error
            ? err.message
            : 'No se pudieron cargar las rutas.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingList(false)
      })

    return () => controller.abort()
  }, [listReloadKey])

  useEffect(() => {
    if (selectedId === null) return

    const controller = new AbortController()

    fetchRouteDetail(selectedId, controller.signal)
      .then((route) => {
        if (controller.signal.aborted) return
        setDetail(route)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudo cargar el detalle de la ruta', err)
        setDetailError(
          err instanceof Error
            ? err.message
            : 'No se pudo cargar el detalle de la ruta.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingDetail(false)
      })

    return () => controller.abort()
  }, [selectedId, detailReloadKey])

  function handleSelectRoute(id: number) {
    setSelectedId(id)
    setDetail(null)
    setDetailError(null)
    setLoadingDetail(true)
  }

  function handleRetryList() {
    setLoadingList(true)
    setListError(null)
    setListReloadKey((key) => key + 1)
  }

  function handleRetryDetail() {
    setDetail(null)
    setDetailError(null)
    setLoadingDetail(true)
    setDetailReloadKey((key) => key + 1)
  }

  async function handleSelect(route: RouteSummary) {
    setSelectingId(route.id)
    setMessage(null)
    setActionError(null)

    try {
      const response = await fetch(`${ROUTES_ENDPOINT}/${route.id}/select`, {
        method: 'POST',
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })

      const data = (await response
        .json()
        .catch(() => null)) as SelectResponse | null

      if (response.status === 401) {
        setActionError(
          'Tu sesión ha caducado. Vuelve a iniciar sesión para elegir una ruta.',
        )
        return
      }

      if (response.ok && data?.userRoute) {
        setActiveRouteId(data.userRoute.routeId)
        setActiveRouteStatus(data.userRoute.status)
        setMessage(
          `Has elegido «${route.name}». La ruta queda marcada como activa.`,
        )
        setProgressReloadKey((key) => key + 1)
        return
      }

      if (response.status === 409) {
        if (typeof data?.activeRouteId === 'number') {
          setActiveRouteId(data.activeRouteId)
        }
        setActionError(data?.error ?? 'Ya tienes una ruta en curso.')
        setProgressReloadKey((key) => key + 1)
        return
      }

      setActionError(data?.error ?? `El servidor respondió ${response.status}.`)
    } catch (err) {
      console.error('No se pudo seleccionar la ruta', err)
      setActionError('No se pudo contactar con el servidor.')
    } finally {
      setSelectingId(null)
    }
  }

  const selectedSummary = routes.find((route) => route.id === selectedId)
  const activeRoute = routes.find((route) => route.id === activeRouteId)
  const activeCompleted = activeRouteStatus === 'COMPLETED'
  const showProgress = Boolean(
    user &&
    (loadingProgress ||
      progressError ||
      (progress &&
        (progress.available || progress.reason !== 'no_active_route'))),
  )
  const progressPercent = progress
    ? Math.min(100, Math.max(0, progress.progressPercent))
    : 0

  return (
    <section className="routes-card" aria-labelledby="routes-title">
      <div className="routes-header">
        <div>
          <h2 id="routes-title">Elige tu ruta</h2>
          <p className="routes-subtitle muted">
            Cinco recorridos, uno por continente. Consulta su trazado antes de
            empezar.
          </p>
        </div>
        {activeRoute && (
          <span className="routes-active-badge">
            {activeCompleted ? 'Completada' : 'En curso'}: {activeRoute.name}
          </span>
        )}
      </div>

      {showProgress && (
        <div className="route-progress">
          {loadingProgress && (
            <p className="routes-loading muted" role="status">
              Calculando tu progreso con Google Health…
            </p>
          )}

          {!loadingProgress && progressError && (
            <p className="routes-message routes-error" role="alert">
              {progressError}
            </p>
          )}

          {!loadingProgress &&
            !progressError &&
            progress?.available &&
            progress.route && (
              <>
                <div className="route-progress-head">
                  <div>
                    <p className="route-progress-name">{progress.route.name}</p>
                    <p className="route-progress-status muted">
                      {activeCompleted ? 'Ruta completada' : 'Ruta en curso'}
                    </p>
                  </div>
                  <span className="route-progress-percent">
                    {percentFormat.format(progressPercent)}%
                  </span>
                </div>

                <div
                  className="route-progress-track"
                  role="progressbar"
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={Math.round(progressPercent)}
                  aria-label={`Progreso en ${progress.route.name}`}
                >
                  <span style={{ width: `${progressPercent}%` }} />
                </div>

                <div className="route-progress-stats">
                  <span>
                    <strong>
                      {distanceFormat.format(progress.distanceWalkedKm)}
                    </strong>{' '}
                    km recorridos
                  </span>
                  <span>
                    <strong>
                      {distanceFormat.format(progress.remainingDistanceKm)}
                    </strong>{' '}
                    km restantes
                  </span>
                  <span>
                    <strong>{integerFormat.format(progress.totalSteps)}</strong>{' '}
                    pasos
                  </span>
                </div>

                {activeCompleted && (
                  <p className="routes-note muted">
                    Has completado esta ruta. Ya puedes elegir otro recorrido.
                  </p>
                )}
              </>
            )}

          {!loadingProgress &&
            !progressError &&
            progress &&
            !progress.available &&
            progress.reason !== 'no_active_route' && (
              <p className="routes-note muted">
                {progress.message ??
                  'No se pudo calcular el progreso con Google Health.'}{' '}
                {progress.linkUrl && (
                  <a href={progress.linkUrl} target="_blank" rel="noreferrer">
                    {progress.linkLabel ?? 'Más información'}
                  </a>
                )}
              </p>
            )}
        </div>
      )}

      {loadingList && (
        <p className="routes-loading muted" role="status">
          Cargando rutas…
        </p>
      )}

      {!loadingList && listError && (
        <div className="routes-blocked routes-error" role="alert">
          <p>{listError}</p>
          <div className="routes-actions">
            <button
              type="button"
              className="btn btn-ghost"
              onClick={handleRetryList}
            >
              Reintentar
            </button>
          </div>
        </div>
      )}

      {!loadingList && !listError && (
        <div className="routes-layout">
          <ul className="routes-list">
            {routes.map((route) => {
              const selected = route.id === selectedId
              const active = route.id === activeRouteId

              return (
                <li key={route.id}>
                  <button
                    type="button"
                    className={`routes-item${selected ? ' routes-item-selected' : ''}`}
                    onClick={() => handleSelectRoute(route.id)}
                    aria-pressed={selected}
                  >
                    <span className="routes-item-name">{route.name}</span>
                    <span className="routes-item-meta">
                      {continentLabel(route.continent)} ·{' '}
                      {distanceFormat.format(route.totalDistanceKm)} km
                    </span>
                    {active && (
                      <span className="routes-item-badge">
                        {activeCompleted ? 'Ruta completada' : 'Ruta en curso'}
                      </span>
                    )}
                  </button>
                </li>
              )
            })}
          </ul>

          <div className="routes-detail">
            {loadingDetail && (
              <p className="routes-loading muted" role="status">
                Cargando recorrido…
              </p>
            )}

            {!loadingDetail && detailError && (
              <div className="routes-blocked routes-error" role="alert">
                <p>{detailError}</p>
                <div className="routes-actions">
                  <button
                    type="button"
                    className="btn btn-ghost"
                    onClick={handleRetryDetail}
                  >
                    Reintentar
                  </button>
                </div>
              </div>
            )}

            {!loadingDetail && !detailError && detail && (
              <>
                <h3>{detail.name}</h3>
                <p className="routes-description">
                  {detail.description ||
                    'Esta ruta todavía no tiene una descripción.'}
                </p>

                <RoutePreview
                  geojson={detail.pathGeoJson}
                  label={detail.name}
                />

                <div className="routes-stats">
                  <span>
                    Continente:{' '}
                    <strong>{continentLabel(detail.continent)}</strong>
                  </span>
                  <span>
                    Distancia total:{' '}
                    <strong>
                      {distanceFormat.format(detail.totalDistanceKm)} km
                    </strong>
                  </span>
                </div>

                <div className="routes-actions">
                  {!user ? (
                    <button
                      type="button"
                      className="btn btn-google"
                      onClick={login}
                    >
                      Inicia sesión para elegir
                    </button>
                  ) : activeRouteId === detail.id ? (
                    <button type="button" className="btn btn-ghost" disabled>
                      {activeCompleted ? 'Ruta completada' : 'Ruta en curso'}
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="btn btn-primary"
                      onClick={() => void handleSelect(detail)}
                      disabled={selectingId !== null}
                    >
                      {selectingId === detail.id
                        ? 'Eligiendo…'
                        : 'Elegir esta ruta'}
                    </button>
                  )}
                </div>

                {activeRoute &&
                  activeRoute.id !== detail.id &&
                  !activeCompleted && (
                    <p className="routes-note muted">
                      Ahora mismo tienes «{activeRoute.name}» en curso. Sólo
                      puede haber una ruta activa cada vez.
                    </p>
                  )}
              </>
            )}

            {!selectedSummary && !loadingDetail && !detailError && (
              <p className="routes-note muted">
                Selecciona una ruta del listado para ver su detalle.
              </p>
            )}

            <div aria-live="polite">
              {message && <p className="routes-message">{message}</p>}
              {actionError && (
                <p className="routes-message routes-error">{actionError}</p>
              )}
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
