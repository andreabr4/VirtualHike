import { useMemo } from 'react'
import {
  buildRouteMap,
  ROUTE_MAP_HEIGHT,
  ROUTE_MAP_WIDTH,
} from './routeGeometry'

// Vista previa cartográfica de la ruta. D3 proyecta el GeoJSON y genera las
// trayectorias SVG del recorrido y de la retícula del mapa.
export function RoutePreview({
  geojson,
  label,
}: {
  geojson: unknown
  label: string
}) {
  const map = useMemo(() => buildRouteMap(geojson), [geojson])

  if (!map) {
    return <p className="routes-preview-empty muted">Sin trazado disponible.</p>
  }

  return (
    <svg
      className="routes-preview"
      viewBox={`0 0 ${ROUTE_MAP_WIDTH} ${ROUTE_MAP_HEIGHT}`}
      role="img"
      aria-label={`Mapa del trazado de ${label}`}
    >
      <rect
        className="routes-map-background"
        width={ROUTE_MAP_WIDTH}
        height={ROUTE_MAP_HEIGHT}
        rx={10}
      />
      {map.graticulePath && (
        <path className="routes-map-graticule" d={map.graticulePath} />
      )}
      <path className="routes-preview-line" d={map.routePath} />
      {map.start && (
        <circle
          className="routes-map-start"
          cx={map.start[0]}
          cy={map.start[1]}
          r={4.5}
        />
      )}
      {map.end && (
        <circle
          className="routes-map-end"
          cx={map.end[0]}
          cy={map.end[1]}
          r={4.5}
        />
      )}
    </svg>
  )
}
