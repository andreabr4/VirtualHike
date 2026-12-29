import { useEffect, useState } from 'react'
import { Link, Navigate } from 'react-router'
import { RoutePreview } from '../routes/RoutePreview'
import {
  distanceFormat,
  fetchRouteDetail,
  integerFormat,
  type RouteDetail,
  type RouteProgressData,
} from '../routes/api'
import { useRouteProgress } from '../routes/useRouteProgress'

function CompletedRouteMap({ progress }: { progress: RouteProgressData }) {
  const routeId = progress.route?.id
  const [detail, setDetail] = useState<RouteDetail | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!routeId) return
    const controller = new AbortController()

    fetchRouteDetail(routeId, controller.signal)
      .then((route) => {
        if (controller.signal.aborted) return
        setDetail(route)
        setFailed(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudo cargar el mapa de la ruta completada', err)
        setFailed(true)
      })

    return () => controller.abort()
  }, [routeId])

  if (detail) {
    return (
      <div className="completed-map">
        <RoutePreview geojson={detail.pathGeoJson} label={detail.name} />
      </div>
    )
  }

  return (
    <p className="routes-preview-empty muted">
      {failed ? 'Sin trazado disponible.' : 'Cargando recorrido…'}
    </p>
  )
}

export function CompletedRoutePage() {
  const { progress, loading, error, reload } = useRouteProgress()

  if (loading) {
    return (
      <p className="page-message muted" role="status">
        Comprobando tu ruta completada…
      </p>
    )
  }

  if (error) {
    return (
      <section className="page-section">
        <div className="routes-blocked routes-error" role="alert">
          <p>{error}</p>
          <div className="routes-actions">
            <button type="button" className="btn btn-ghost" onClick={reload}>
              Reintentar
            </button>
          </div>
        </div>
      </section>
    )
  }

  if (!progress || !progress.available) {
    return (
      <section className="page-section">
        <div className="routes-blocked" role="status">
          <p>
            {progress?.message ?? 'Todavía no has completado ninguna ruta.'}
          </p>
          <div className="routes-actions">
            <Link to="/rutas" className="btn btn-primary">
              Elegir una ruta
            </Link>
          </div>
        </div>
      </section>
    )
  }

  if (!progress.route) {
    return (
      <p className="page-message muted">No hay datos de la ruta completada.</p>
    )
  }

  if (progress.userRoute?.status === 'IN_PROGRESS') {
    return <Navigate to="/ruta" replace />
  }

  const days = (progress.days ?? []).filter((day) => day.steps > 0).length

  return (
    <section className="completed-page" aria-labelledby="completed-title">
      <span className="completed-icon" aria-hidden="true">
        ✓
      </span>
      <h1 id="completed-title">¡Ruta completada!</h1>
      <p className="completed-subtitle muted">
        Has recorrido los {distanceFormat.format(progress.totalDistanceKm)} km
        del {progress.route.name}.
      </p>

      <div className="completed-stats-grid">
        <article className="stat-card stat-card-centered">
          <p className="stat-card-label">Kilómetros</p>
          <p className="stat-card-value">
            {distanceFormat.format(progress.distanceWalkedKm)}
          </p>
        </article>
        <article className="stat-card stat-card-centered">
          <p className="stat-card-label">Días caminando</p>
          <p className="stat-card-value">{integerFormat.format(days)}</p>
        </article>
        <article className="stat-card stat-card-centered">
          <p className="stat-card-label">Pasos totales</p>
          <p className="stat-card-value">
            {integerFormat.format(progress.totalSteps)}
          </p>
        </article>
      </div>

      <CompletedRouteMap progress={progress} />

      <div className="completed-actions">
        <Link to="/rutas" className="btn btn-primary">
          Elegir nueva ruta
        </Link>
        <Link to="/estadisticas" className="btn btn-ghost">
          Ver estadísticas
        </Link>
      </div>

      <p className="routes-note muted">
        Puedes empezar otro de los cinco recorridos cuando quieras.
      </p>
    </section>
  )
}
