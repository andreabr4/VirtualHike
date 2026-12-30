import { Link, Navigate } from 'react-router'
import { useAuth } from '../auth/context'
import { ActiveRouteMap } from '../routes/ActiveRouteMap'
import { continentLabel, distanceFormat, integerFormat } from '../routes/api'
import { useRouteProgress } from '../routes/useRouteProgress'

export function ActiveRoutePage() {
  const { user, reconnect } = useAuth()
  const { progress, loading, error, reload } = useRouteProgress()

  if (loading) {
    return (
      <p className="page-message muted" role="status">
        Calculando tu progreso con Google Health…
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

  if (!progress) {
    return <p className="page-message muted">No hay progreso disponible.</p>
  }

  if (!progress.available) {
    if (progress.reason === 'no_active_route') {
      return (
        <section className="page-section">
          <div className="routes-header">
            <div>
              <h2>Ruta en curso</h2>
              <p className="routes-subtitle muted">
                Todavía no has elegido ninguna ruta.
              </p>
            </div>
          </div>
          <div className="routes-actions">
            <Link to="/rutas" className="btn btn-primary">
              Elegir una ruta
            </Link>
          </div>
        </section>
      )
    }

    return (
      <section className="page-section">
        <div className="routes-blocked" role="status">
          <p>
            {progress.message ??
              'No se pudo calcular el progreso con Google Health.'}
          </p>
          {progress.detail && (
            <p className="health-detail">{progress.detail}</p>
          )}
          <div className="routes-actions">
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
            <button type="button" className="btn btn-ghost" onClick={reload}>
              Comprobar de nuevo
            </button>
          </div>
        </div>
      </section>
    )
  }

  if (!progress.route) {
    return <p className="page-message muted">La ruta activa no tiene datos.</p>
  }

  if (progress.userRoute?.status === 'COMPLETED') {
    return <Navigate to="/completada" replace />
  }

  return (
    <section className="page-section active-route-page">
      <div className="routes-header">
        <div>
          <h2>Ruta en curso</h2>
          <p className="routes-subtitle muted">
            {progress.route.name} · {continentLabel(progress.route.continent)}
          </p>
        </div>
      </div>

      <div className="map-panel">
        <span className="map-label" aria-hidden="true">
          MAPA
        </span>
        <ActiveRouteMap
          key={progress.route.id}
          routeId={progress.route.id}
          routeName={progress.route.name}
          distanceWalkedKm={progress.distanceWalkedKm}
          totalDistanceKm={progress.totalDistanceKm}
          avatarUrl={user?.avatarUrl ?? ''}
          userName={user?.name ?? ''}
          userEmail={user?.email ?? ''}
        />
      </div>

      <div className="route-active-meta">
        <div className="route-progress-stats">
          <span>
            <strong>{distanceFormat.format(progress.distanceWalkedKm)}</strong>{' '}
            km recorridos
          </span>
          <span>
            <strong>
              {distanceFormat.format(progress.remainingDistanceKm)}
            </strong>{' '}
            km restantes
          </span>
          <span>
            <strong>{integerFormat.format(progress.totalSteps)}</strong> pasos
          </span>
        </div>
      </div>
    </section>
  )
}
