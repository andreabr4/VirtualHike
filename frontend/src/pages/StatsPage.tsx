import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { useAuth } from '../auth/context'
import { RoutePreview } from '../routes/RoutePreview'
import {
  distanceFormat,
  fetchRouteDetail,
  integerFormat,
  percentFormat,
  type ProgressDay,
  type RouteDetail,
  type RouteProgressData,
} from '../routes/api'
import { useRouteProgress } from '../routes/useRouteProgress'

const decimalFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 1,
})
const weekdayFormat = new Intl.DateTimeFormat('es-ES', { weekday: 'narrow' })
const longDateFormat = new Intl.DateTimeFormat('es-ES', {
  day: 'numeric',
  month: 'short',
  year: 'numeric',
})

function parseDate(value: string): Date {
  return value.includes('T') ? new Date(value) : new Date(`${value}T00:00:00`)
}

function formatCivilDate(value: string | undefined): string {
  if (!value) return '—'
  return longDateFormat.format(parseDate(value))
}

function formatWeekday(date: string): string {
  return weekdayFormat.format(parseDate(date)).replace('.', '')
}

function walkingDays(progress: RouteProgressData): number {
  return (progress.days ?? []).filter((day) => day.steps > 0).length
}

function renderStats(progress: RouteProgressData) {
  const days = walkingDays(progress)
  const totalKm = progress.distanceWalkedKm
  const average = days > 0 ? totalKm / days : 0
  const recentDays = (progress.days ?? []).slice(-7)
  const maxRecentKm = Math.max(0.01, ...recentDays.map((day) => day.distanceKm))
  const peakDay = recentDays.reduce<ProgressDay | undefined>(
    (best, day) => (!best || day.distanceKm > best.distanceKm ? day : best),
    undefined,
  )
  const recentAverage =
    recentDays.length > 0
      ? recentDays.reduce((sum, day) => sum + day.distanceKm, 0) /
        recentDays.length
      : 0

  return (
    <div className="stats-content">
      <div className="stats-summary-grid">
        <article className="stat-card">
          <p className="stat-card-label">Kilómetros recorridos</p>
          <p className="stat-card-value">{distanceFormat.format(totalKm)} km</p>
          <p className="stat-card-hint">
            {percentFormat.format(progress.progressPercent)} % de la ruta
          </p>
        </article>

        <article className="stat-card">
          <p className="stat-card-label">Kilómetros restantes</p>
          <p className="stat-card-value">
            {distanceFormat.format(progress.remainingDistanceKm)} km
          </p>
          <p className="stat-card-hint">
            Faltan {distanceFormat.format(progress.remainingDistanceKm)} km
          </p>
        </article>

        <article className="stat-card">
          <p className="stat-card-label">Días caminando</p>
          <p className="stat-card-value">{integerFormat.format(days)}</p>
          <p className="stat-card-hint">
            Desde {formatCivilDate(progress.userRoute?.startedAt)}
          </p>
        </article>

        <article className="stat-card">
          <p className="stat-card-label">Pasos totales</p>
          <p className="stat-card-value">
            {integerFormat.format(progress.totalSteps)}
          </p>
          <p className="stat-card-hint">
            Media de {decimalFormat.format(average)} km/día
          </p>
        </article>
      </div>

      <article className="stats-panel stats-route-panel">
        <div>
          <h2>Recorrido completo</h2>
          <p className="stats-panel-subtitle muted">
            {progress.route?.name} ·{' '}
            {distanceFormat.format(progress.totalDistanceKm)} km
          </p>
        </div>
        <StatsRouteMap progress={progress} />
      </article>

      <div className="stats-two-columns">
        <article className="stats-panel">
          <div className="stats-panel-head">
            <div>
              <h2>Actividad de los últimos 7 días</h2>
              <p className="stats-panel-subtitle muted">km por día</p>
            </div>
            {recentDays.length > 0 && (
              <p className="stats-average">
                Media: {decimalFormat.format(recentAverage)} km/día
              </p>
            )}
          </div>

          {recentDays.length === 0 ? (
            <p className="muted">Todavía no hay actividad registrada.</p>
          ) : (
            <div
              className="stats-chart"
              role="img"
              aria-label="Kilómetros diarios de los últimos siete días"
            >
              {recentDays.map((day) => {
                const height = Math.max(
                  4,
                  Math.round((day.distanceKm / maxRecentKm) * 100),
                )
                const isPeak = day.date === peakDay?.date && day.distanceKm > 0
                return (
                  <div
                    className={`stats-bar${isPeak ? ' stats-bar-peak' : ''}`}
                    key={day.date}
                  >
                    <span className="stats-bar-value">
                      {decimalFormat.format(day.distanceKm)}
                    </span>
                    <div
                      className="stats-bar-track"
                      title={`${day.date}: ${distanceFormat.format(day.distanceKm)} km`}
                    >
                      <span
                        className="stats-bar-fill"
                        style={{ height: `${height}%` }}
                      />
                    </div>
                    <span className="stats-bar-label">
                      {formatWeekday(day.date)}
                    </span>
                  </div>
                )
              })}
            </div>
          )}
        </article>

        <article className="stats-panel">
          <h2>Fechas del reto</h2>
          <dl className="stats-dates">
            <div>
              <dt>Inicio de la ruta</dt>
              <dd>{formatCivilDate(progress.userRoute?.startedAt)}</dd>
            </div>
            <div>
              <dt>Última actividad</dt>
              <dd>{formatCivilDate(progress.endDate)}</dd>
            </div>
          </dl>
        </article>
      </div>

      <p className="stats-footnote muted">
        Los datos se sincronizan con Google Health al abrir la web.
      </p>
    </div>
  )
}

function StatsRouteMap({ progress }: { progress: RouteProgressData }) {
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
        console.error('No se pudo cargar el mapa de estadísticas', err)
        setFailed(true)
      })

    return () => controller.abort()
  }, [routeId])

  if (detail) {
    return (
      <div className="stats-route-map">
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

export function StatsPage() {
  const { reconnect } = useAuth()
  const { progress, loading, error, reload } = useRouteProgress()

  return (
    <section className="page-section" aria-labelledby="stats-page-title">
      <div className="routes-header">
        <div>
          <h2 id="stats-page-title">Estadísticas</h2>
          <p className="routes-subtitle muted">
            {progress?.route
              ? `Resumen del reto actual: ${progress.route.name}`
              : 'Resumen del reto actual'}
          </p>
        </div>
      </div>

      {loading && (
        <p className="page-message muted" role="status">
          Calculando tus estadísticas con Google Health…
        </p>
      )}

      {!loading && error && (
        <div className="routes-blocked routes-error" role="alert">
          <p>{error}</p>
          <div className="routes-actions">
            <button type="button" className="btn btn-ghost" onClick={reload}>
              Reintentar
            </button>
          </div>
        </div>
      )}

      {!loading &&
        !error &&
        progress &&
        progress.available &&
        progress.route &&
        renderStats(progress)}

      {!loading && !error && progress && !progress.available && (
        <div className="routes-blocked" role="status">
          <p>
            {progress.message ??
              'Todavía no se pueden mostrar las estadísticas de tu ruta.'}
          </p>
          {progress.detail && (
            <p className="health-detail">{progress.detail}</p>
          )}
          <div className="routes-actions">
            {progress.reason === 'no_active_route' && (
              <Link to="/rutas" className="btn btn-primary">
                Elegir una ruta
              </Link>
            )}
            {progress.linkUrl && (
              <a
                className="btn btn-google"
                href={progress.linkUrl}
                target="_blank"
                rel="noreferrer"
              >
                {progress.linkLabel ?? 'Más información'}
              </a>
            )}
            {(progress.reason === 'reauth_required' ||
              progress.reason === 'scope_missing') && (
              <button
                type="button"
                className="btn btn-google"
                onClick={reconnect}
              >
                Volver a autorizar con Google
              </button>
            )}
            {progress.reason !== 'no_active_route' && (
              <button type="button" className="btn btn-ghost" onClick={reload}>
                Comprobar de nuevo
              </button>
            )}
          </div>
        </div>
      )}
    </section>
  )
}
