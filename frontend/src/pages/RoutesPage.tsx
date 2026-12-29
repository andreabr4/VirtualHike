import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useAuth } from '../auth/context'
import { RoutePreview } from '../routes/RoutePreview'
import {
  continentLabel,
  distanceFormat,
  fetchRouteDetail,
  fetchRouteProgress,
  fetchRoutes,
  percentFormat,
  selectRoute,
  type RouteDetail,
  type RouteProgressData,
  type RouteSummary,
} from '../routes/api'

export function RoutesPage() {
  const { user, login } = useAuth()
  const navigate = useNavigate()
  const [routes, setRoutes] = useState<RouteSummary[]>([])
  const [loadingList, setLoadingList] = useState(true)
  const [listError, setListError] = useState<string | null>(null)
  const [listReloadKey, setListReloadKey] = useState(0)

  const [details, setDetails] = useState<Record<number, RouteDetail>>({})
  const [mapErrors, setMapErrors] = useState<Record<number, boolean>>({})

  const [activeRouteId, setActiveRouteId] = useState<number | null>(null)
  const [activeRouteStatus, setActiveRouteStatus] = useState<string | null>(
    null,
  )
  const [selectingId, setSelectingId] = useState<number | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  const [progress, setProgress] = useState<RouteProgressData | null>(null)
  const [loadingProgress, setLoadingProgress] = useState(true)
  const [progressError, setProgressError] = useState<string | null>(null)
  const [progressReloadKey, setProgressReloadKey] = useState(0)

  const userID = user?.id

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
    if (routes.length === 0) return

    const controller = new AbortController()

    for (const route of routes) {
      fetchRouteDetail(route.id, controller.signal)
        .then((routeDetail) => {
          if (controller.signal.aborted) return
          setDetails((current) => ({
            ...current,
            [routeDetail.id]: routeDetail,
          }))
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return
          console.error(`No se pudo cargar el mapa de la ruta ${route.id}`, err)
          setMapErrors((current) => ({ ...current, [route.id]: true }))
        })
    }

    return () => controller.abort()
  }, [routes])

  function handleRetryList() {
    setLoadingList(true)
    setListError(null)
    setDetails({})
    setMapErrors({})
    setListReloadKey((key) => key + 1)
  }

  async function handleSelect(route: RouteSummary) {
    setSelectingId(route.id)
    setActionError(null)

    try {
      const { status, data } = await selectRoute(route.id)

      if (status === 401) {
        setActionError(
          'Tu sesión ha caducado. Vuelve a iniciar sesión para elegir una ruta.',
        )
        return
      }

      if (status >= 200 && status < 300 && data?.userRoute) {
        navigate('/ruta')
        return
      }

      if (status === 409) {
        if (typeof data?.activeRouteId === 'number') {
          setActiveRouteId(data.activeRouteId)
        }
        setActionError(data?.error ?? 'Ya tienes una ruta en curso.')
        setProgressReloadKey((key) => key + 1)
        return
      }

      setActionError(data?.error ?? `El servidor respondió ${status}.`)
    } catch (err) {
      console.error('No se pudo seleccionar la ruta', err)
      setActionError('No se pudo contactar con el servidor.')
    } finally {
      setSelectingId(null)
    }
  }

  const activeCompleted = activeRouteStatus === 'COMPLETED'
  const showProgress = Boolean(
    user &&
    (loadingProgress ||
      progressError ||
      (progress &&
        (progress.available || progress.reason !== 'no_active_route'))),
  )
  const hasAvailableProgress = Boolean(
    !loadingProgress && !progressError && progress?.available && progress.route,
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
            Cinco recorridos, uno por continente. Solo puedes tener una ruta en
            curso.
          </p>
        </div>
      </div>

      {showProgress && (
        <div
          className={`route-banner${hasAvailableProgress ? '' : ' route-banner-single'}`}
        >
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

          {hasAvailableProgress && progress?.route && (
            <>
              <div className="route-banner-info">
                <p className="route-banner-label">
                  {activeCompleted ? 'Ruta completada' : 'Ruta en curso'}
                </p>
                <p className="route-banner-name">
                  {progress.route.name} ·{' '}
                  {continentLabel(progress.route.continent)}
                </p>
              </div>

              <div className="route-banner-progress">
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
                <span className="route-progress-percent">
                  {percentFormat.format(progressPercent)} %
                </span>
              </div>

              <Link
                to={activeCompleted ? '/completada' : '/ruta'}
                className="btn btn-primary route-banner-action"
              >
                {activeCompleted ? 'Ver ruta' : 'Continuar ruta'}
              </Link>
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

      {actionError && (
        <p className="routes-message routes-error" role="alert">
          {actionError}
        </p>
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
        <div className="routes-grid">
          {routes.map((route) => {
            const active = route.id === activeRouteId
            const detail = details[route.id]

            return (
              <article
                key={route.id}
                className={`route-card${active ? ' route-card-active' : ''}`}
              >
                <div className="route-card-map">
                  <span className="map-label" aria-hidden="true">
                    MAPA
                  </span>
                  {detail ? (
                    <RoutePreview
                      geojson={detail.pathGeoJson}
                      label={route.name}
                    />
                  ) : mapErrors[route.id] ? (
                    <p className="routes-preview-empty muted">
                      Sin trazado disponible.
                    </p>
                  ) : (
                    <p className="route-card-map-loading muted">
                      Cargando mapa…
                    </p>
                  )}
                </div>

                <p className="route-card-continent">
                  {continentLabel(route.continent)}
                </p>
                <h3 className="route-card-name">{route.name}</h3>
                <p className="route-card-distance">
                  {distanceFormat.format(route.totalDistanceKm)} km
                </p>
                <p className="route-card-description">
                  {route.description ||
                    'Esta ruta todavía no tiene una descripción.'}
                </p>

                <div className="route-card-footer">
                  {active && (
                    <span className="route-card-badge">
                      {activeCompleted ? 'Completada' : 'En curso'}
                    </span>
                  )}

                  {!user ? (
                    <button
                      type="button"
                      className="btn btn-google route-card-action"
                      onClick={login}
                    >
                      Iniciar sesión
                    </button>
                  ) : active ? (
                    <Link
                      to={activeCompleted ? '/completada' : '/ruta'}
                      className="btn btn-primary route-card-action"
                    >
                      {activeCompleted ? 'Ver ruta' : 'Continuar'}
                    </Link>
                  ) : (
                    <button
                      type="button"
                      className="btn btn-ghost route-card-action"
                      onClick={() => void handleSelect(route)}
                      disabled={selectingId !== null}
                    >
                      {selectingId === route.id ? 'Eligiendo…' : 'Seleccionar'}
                    </button>
                  )}
                </div>
              </article>
            )
          })}
        </div>
      )}
    </section>
  )
}
