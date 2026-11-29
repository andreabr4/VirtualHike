import { useEffect, useState } from 'react'
import { useAuth } from '../auth/context'

type HealthDay = {
  date: string
  steps: number
  distanceKm: number
}

type HealthSummaryData = {
  available: boolean
  reason?: string
  message?: string
  detail?: string
  linkLabel?: string
  linkUrl?: string
  healthUserId?: string
  startDate?: string
  endDate?: string
  days?: HealthDay[]
  totalSteps: number
  totalDistanceKm: number
}

const SUMMARY_ENDPOINT = '/api/health/summary'

const integerFormat = new Intl.NumberFormat('es-ES')
const decimalFormat = new Intl.NumberFormat('es-ES', {
  maximumFractionDigits: 2,
})
const weekdayFormat = new Intl.DateTimeFormat('es-ES', { weekday: 'short' })
const dayFormat = new Intl.DateTimeFormat('es-ES', {
  day: 'numeric',
  month: 'short',
})

// Fecha civil del navegador: Google Health agrupa los pasos por día natural,
// así que conviene usar la zona horaria del usuario y no la del servidor.
function localToday(): string {
  const now = new Date()
  const month = String(now.getMonth() + 1).padStart(2, '0')
  const day = String(now.getDate()).padStart(2, '0')
  return `${now.getFullYear()}-${month}-${day}`
}

function parseCivilDate(date: string): Date {
  return new Date(`${date}T00:00:00`)
}

function formatWeekday(date: string): string {
  return weekdayFormat.format(parseCivilDate(date)).replace('.', '')
}

function formatDay(date: string): string {
  return dayFormat.format(parseCivilDate(date))
}

async function fetchHealthSummary(
  signal?: AbortSignal,
): Promise<HealthSummaryData> {
  const response = await fetch(`${SUMMARY_ENDPOINT}?today=${localToday()}`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
    signal,
  })

  if (!response.ok) {
    let message = `El servidor respondió ${response.status}.`
    try {
      const data = (await response.json()) as { error?: string }
      if (data.error) message = data.error
    } catch {
      // El cuerpo no era JSON; se mantiene el mensaje de respaldo.
    }
    throw new Error(message)
  }

  return (await response.json()) as HealthSummaryData
}

// Tarjeta que muestra la actividad que el backend ha leído de Google Health
// con el token obtenido durante el inicio de sesión.
export function HealthSummary() {
  const { user, reconnect } = useAuth()
  const [data, setData] = useState<HealthSummaryData | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [reloadKey, setReloadKey] = useState(0)
  const userID = user?.id

  useEffect(() => {
    if (!userID) return

    const controller = new AbortController()

    fetchHealthSummary(controller.signal)
      .then((summary) => {
        if (controller.signal.aborted) return
        setData(summary)
        setError(null)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudieron cargar los datos de Google Health', err)
        setData(null)
        setError(
          err instanceof Error
            ? err.message
            : 'No se pudieron cargar los datos de Google Health.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setRefreshing(false)
      })

    return () => controller.abort()
  }, [userID, reloadKey])

  if (!user) return null

  const loading = data === null && error === null

  function handleRefresh() {
    setRefreshing(true)
    setError(null)
    setReloadKey((key) => key + 1)
  }

  const days = data?.days ?? []
  const todaySteps = days.length > 0 ? days[days.length - 1].steps : 0
  const maxSteps = Math.max(1, ...days.map((day) => day.steps))
  const needsReconnect =
    data?.reason === 'reauth_required' || data?.reason === 'scope_missing'

  return (
    <section className="health-card" aria-labelledby="health-title">
      <div className="health-header">
        <div>
          <h2 id="health-title">Tu actividad en Google Health</h2>
          <p className="health-subtitle muted">
            Pasos y distancia de los últimos 7 días
          </p>
        </div>
        <button
          type="button"
          className="btn btn-ghost"
          onClick={handleRefresh}
          disabled={loading || refreshing}
        >
          {refreshing ? 'Cargando…' : 'Actualizar'}
        </button>
      </div>

      {loading && (
        <p className="health-loading muted" role="status">
          Consultando tus datos en Google Health…
        </p>
      )}

      {!loading && error && (
        <div className="health-blocked health-error" role="alert">
          <p>{error}</p>
          <div className="health-actions">
            <button
              type="button"
              className="btn btn-ghost"
              onClick={handleRefresh}
            >
              Reintentar
            </button>
          </div>
        </div>
      )}

      {!loading && !error && data && !data.available && (
        <div className="health-blocked" role="status">
          <p>
            {data.message ??
              'Todavía no se pueden mostrar tus datos de Google Health.'}
          </p>
          {data.detail && <p className="health-detail">{data.detail}</p>}
          <div className="health-actions">
            {data.linkUrl && (
              <a
                className="btn btn-google"
                href={data.linkUrl}
                target="_blank"
                rel="noreferrer"
              >
                {data.linkLabel ?? 'Más información'}
              </a>
            )}
            {needsReconnect && (
              <button
                type="button"
                className="btn btn-google"
                onClick={reconnect}
              >
                Volver a autorizar con Google
              </button>
            )}
            <button
              type="button"
              className="btn btn-ghost"
              onClick={handleRefresh}
            >
              Comprobar de nuevo
            </button>
          </div>
        </div>
      )}

      {!loading && !error && data?.available && (
        <>
          <div className="health-totals">
            <div className="health-stat">
              <span className="health-stat-value">
                {integerFormat.format(data.totalSteps)}
              </span>
              <span className="health-stat-label">pasos en 7 días</span>
            </div>
            <div className="health-stat">
              <span className="health-stat-value">
                {decimalFormat.format(data.totalDistanceKm)}
              </span>
              <span className="health-stat-label">km recorridos</span>
            </div>
            <div className="health-stat">
              <span className="health-stat-value">
                {integerFormat.format(todaySteps)}
              </span>
              <span className="health-stat-label">pasos hoy</span>
            </div>
          </div>

          <div
            className="health-chart"
            role="img"
            aria-label="Pasos diarios de los últimos siete días"
          >
            {days.map((day) => {
              const height = Math.max(
                4,
                Math.round((day.steps / maxSteps) * 100),
              )
              return (
                <div className="health-bar" key={day.date}>
                  <span className="health-bar-value">
                    {day.steps > 0 ? integerFormat.format(day.steps) : ''}
                  </span>
                  <div
                    className="health-bar-track"
                    title={`${formatDay(day.date)}: ${integerFormat.format(day.steps)} pasos`}
                  >
                    <span
                      className="health-bar-fill"
                      style={{ height: `${height}%` }}
                    />
                  </div>
                  <span className="health-bar-label">
                    {formatWeekday(day.date)}
                  </span>
                </div>
              )
            })}
          </div>

          {data.totalSteps === 0 ? (
            <p className="health-note muted">
              Google Health no tiene pasos registrados en este periodo.
              Comprueba que tu móvil o smartwatch esté sincronizando la
              actividad.
            </p>
          ) : (
            <p className="health-note muted">
              Datos leídos de Google Health al iniciar sesión. Se actualizan
              cuando vuelves a entrar o pulsas «Actualizar».
            </p>
          )}
        </>
      )}
    </section>
  )
}
