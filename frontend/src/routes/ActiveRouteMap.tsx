import { useEffect, useId, useMemo, useState } from 'react'
import { geoPath, type GeoPermissibleObjects } from 'd3'
import { initials } from '../auth/initials'
import { buildRouteMap, locateOnRoute } from './routeGeometry'

type ActiveRouteDetail = {
  id: number
  name: string
  pathGeoJson: unknown
}

type ActiveRouteMapProps = {
  routeId: number
  routeName: string
  distanceWalkedKm: number
  totalDistanceKm: number
  avatarUrl: string
  userName: string
  userEmail: string
}

const ACTIVE_MAP_WIDTH = 1000
const ACTIVE_MAP_HEIGHT = 460
const ACTIVE_MAP_PADDING = 46
const AVATAR_RADIUS = 16
const AVATAR_RING = 19

async function fetchRouteDetail(
  id: number,
  signal?: AbortSignal,
): Promise<ActiveRouteDetail> {
  const response = await fetch(`/api/routes/${id}`, {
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
      // El cuerpo no era JSON; se usa el mensaje de respaldo.
    }
    throw new Error(message)
  }

  const data = (await response.json()) as { route?: ActiveRouteDetail }
  if (!data.route) {
    throw new Error('La ruta no tiene detalle disponible.')
  }

  return data.route
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}

// Mapa de la ruta activa. Reutiliza la proyección de D3 de la vista previa y
// coloca el avatar del usuario en el punto del trazado que corresponde a su
// distancia recorrida, destacando además el tramo ya completado.
export function ActiveRouteMap({
  routeId,
  routeName,
  distanceWalkedKm,
  totalDistanceKm,
  avatarUrl,
  userName,
  userEmail,
}: ActiveRouteMapProps) {
  const [detail, setDetail] = useState<ActiveRouteDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [reloadKey, setReloadKey] = useState(0)
  const [failedAvatarUrl, setFailedAvatarUrl] = useState<string | null>(null)

  const clipId = `active-route-avatar-${useId().replace(/:/g, '')}`

  useEffect(() => {
    const controller = new AbortController()

    fetchRouteDetail(routeId, controller.signal)
      .then((route) => {
        if (controller.signal.aborted) return
        setDetail(route)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudo cargar el mapa de la ruta activa', err)
        setError(
          err instanceof Error
            ? err.message
            : 'No se pudo cargar el mapa de la ruta activa.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })

    return () => controller.abort()
  }, [routeId, reloadKey])

  const map = useMemo(
    () =>
      detail
        ? buildRouteMap(
            detail.pathGeoJson,
            ACTIVE_MAP_WIDTH,
            ACTIVE_MAP_HEIGHT,
            ACTIVE_MAP_PADDING,
          )
        : null,
    [detail],
  )

  const fraction =
    totalDistanceKm > 0
      ? Math.min(1, Math.max(0, distanceWalkedKm / totalDistanceKm))
      : 0

  const location = useMemo(
    () => (map ? locateOnRoute(map.lines, fraction) : null),
    [map, fraction],
  )

  const walkedPath = useMemo(() => {
    if (!map || !location) return null

    const geometry = {
      type: 'MultiLineString',
      coordinates: location.walkedLines,
    } as unknown as GeoPermissibleObjects

    return geoPath(map.projection)(geometry)
  }, [map, location])

  const avatarPoint = map && location ? map.projection(location.position) : null
  const showImage = Boolean(avatarUrl) && failedAvatarUrl !== avatarUrl
  const percent = Math.round(fraction * 100)

  function handleRetry() {
    setLoading(true)
    setError(null)
    setReloadKey((key) => key + 1)
  }

  if (loading) {
    return (
      <p className="routes-loading muted" role="status">
        Cargando el mapa de la ruta…
      </p>
    )
  }

  if (error) {
    return (
      <div className="routes-blocked routes-error" role="alert">
        <p>{error}</p>
        <div className="routes-actions">
          <button type="button" className="btn btn-ghost" onClick={handleRetry}>
            Reintentar
          </button>
        </div>
      </div>
    )
  }

  if (!map || !location || !avatarPoint) {
    return <p className="routes-preview-empty muted">Sin trazado disponible.</p>
  }

  const startLabel =
    map.start !== null
      ? {
          x: clamp(
            map.start[0] > ACTIVE_MAP_WIDTH - 110
              ? map.start[0] - 12
              : map.start[0] + 12,
            12,
            ACTIVE_MAP_WIDTH - 12,
          ),
          y: clamp(map.start[1] + 20, 18, ACTIVE_MAP_HEIGHT - 70),
          anchor:
            map.start[0] > ACTIVE_MAP_WIDTH - 110
              ? ('end' as const)
              : ('start' as const),
        }
      : null

  const endLabel =
    map.end !== null
      ? {
          x: clamp(
            map.end[0] > ACTIVE_MAP_WIDTH - 110
              ? map.end[0] - 12
              : map.end[0] + 12,
            12,
            ACTIVE_MAP_WIDTH - 12,
          ),
          y: clamp(
            map.end[1] < 34 ? map.end[1] + 20 : map.end[1] - 14,
            14,
            ACTIVE_MAP_HEIGHT - 14,
          ),
          anchor:
            map.end[0] > ACTIVE_MAP_WIDTH - 110
              ? ('end' as const)
              : ('start' as const),
        }
      : null

  const legendY = ACTIVE_MAP_HEIGHT - 64

  return (
    <svg
      className="routes-preview active-route-map"
      viewBox={`0 0 ${ACTIVE_MAP_WIDTH} ${ACTIVE_MAP_HEIGHT}`}
      role="img"
      aria-label={`Mapa de ${routeName} con tu avatar al ${percent}% del recorrido`}
    >
      <defs>
        <clipPath id={clipId}>
          <circle cx={avatarPoint[0]} cy={avatarPoint[1]} r={AVATAR_RADIUS} />
        </clipPath>
      </defs>
      <rect
        className="routes-map-background"
        width={ACTIVE_MAP_WIDTH}
        height={ACTIVE_MAP_HEIGHT}
        rx={10}
      />
      {map.graticulePath && (
        <path className="routes-map-graticule" d={map.graticulePath} />
      )}
      <path className="active-route-pending" d={map.routePath} />
      {walkedPath && <path className="active-route-walked" d={walkedPath} />}
      {map.start && (
        <circle
          className="routes-map-start"
          cx={map.start[0]}
          cy={map.start[1]}
          r={5}
        />
      )}
      {map.end && (
        <circle
          className="routes-map-end"
          cx={map.end[0]}
          cy={map.end[1]}
          r={5}
        />
      )}
      {startLabel && (
        <text
          className="active-route-label"
          x={startLabel.x}
          y={startLabel.y}
          textAnchor={startLabel.anchor}
        >
          Inicio
        </text>
      )}
      {endLabel && (
        <text
          className="active-route-label"
          x={endLabel.x}
          y={endLabel.y}
          textAnchor={endLabel.anchor}
        >
          Meta
        </text>
      )}
      <g className="route-avatar">
        <circle
          className="route-avatar-shadow"
          cx={avatarPoint[0]}
          cy={avatarPoint[1] + 2}
          r={AVATAR_RING}
        />
        <circle
          className="route-avatar-ring"
          cx={avatarPoint[0]}
          cy={avatarPoint[1]}
          r={AVATAR_RING}
        />
        {showImage ? (
          <image
            href={avatarUrl}
            x={avatarPoint[0] - AVATAR_RADIUS}
            y={avatarPoint[1] - AVATAR_RADIUS}
            width={AVATAR_RADIUS * 2}
            height={AVATAR_RADIUS * 2}
            clipPath={`url(#${clipId})`}
            preserveAspectRatio="xMidYMid slice"
            onError={() => setFailedAvatarUrl(avatarUrl)}
          />
        ) : (
          <>
            <circle
              className="route-avatar-fallback"
              cx={avatarPoint[0]}
              cy={avatarPoint[1]}
              r={AVATAR_RADIUS}
            />
            <text
              className="route-avatar-initials"
              x={avatarPoint[0]}
              y={avatarPoint[1]}
              textAnchor="middle"
              dominantBaseline="central"
            >
              {initials(userName, userEmail)}
            </text>
          </>
        )}
      </g>

      <g className="active-route-legend">
        <rect
          className="active-route-legend-bg"
          x={24}
          y={legendY}
          width={310}
          height={44}
          rx={10}
        />
        <circle
          className="active-route-legend-dot-ring"
          cx={46}
          cy={legendY + 22}
          r={8}
        />
        <circle
          className="active-route-legend-dot"
          cx={46}
          cy={legendY + 22}
          r={4}
        />
        <text
          className="active-route-legend-text"
          x={62}
          y={legendY + 22}
          dominantBaseline="central"
        >
          Tu avatar
        </text>
        <line
          className="active-route-legend-line"
          x1={160}
          y1={legendY + 22}
          x2={186}
          y2={legendY + 22}
        />
        <text
          className="active-route-legend-text"
          x={196}
          y={legendY + 22}
          dominantBaseline="central"
        >
          Ruta pendiente
        </text>
      </g>
    </svg>
  )
}
