import { useMemo } from 'react'
import {
  geoBounds,
  geoGraticule,
  geoMercator,
  geoPath,
  type GeoPermissibleObjects,
} from 'd3'

type Position = [number, number]

const WIDTH = 520
const HEIGHT = 260
const PADDING = 18

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isPosition(value: unknown): value is Position {
  if (!Array.isArray(value) || value.length < 2) return false

  const [longitude, latitude] = value
  return (
    typeof longitude === 'number' &&
    typeof latitude === 'number' &&
    Number.isFinite(longitude) &&
    Number.isFinite(latitude)
  )
}

// Comprueba que el valor tiene la forma mínima de un objeto GeoJSON que
// d3-geo puede dibujar (FeatureCollection, Feature, geometrías, etc.).
function toGeoJSON(value: unknown): GeoPermissibleObjects | null {
  if (!isRecord(value) || typeof value.type !== 'string') return null

  switch (value.type) {
    case 'FeatureCollection':
      if (!Array.isArray(value.features) || value.features.length === 0) {
        return null
      }
      break
    case 'Feature':
      if (!isRecord(value.geometry)) return null
      break
    case 'GeometryCollection':
      if (!Array.isArray(value.geometries) || value.geometries.length === 0) {
        return null
      }
      break
    case 'Point':
    case 'MultiPoint':
    case 'LineString':
    case 'MultiLineString':
    case 'Polygon':
    case 'MultiPolygon':
      if (!Array.isArray(value.coordinates)) return null
      break
    default:
      return null
  }

  return value as unknown as GeoPermissibleObjects
}

// Obtiene la primera y la última coordenada del recorrido para marcar el
// inicio y el final sobre el mapa.
function findEndpoints(value: unknown): {
  start: Position
  end: Position
} | null {
  let start: Position | null = null
  let end: Position | null = null

  function visitCoordinates(coordinates: unknown): void {
    if (!Array.isArray(coordinates)) return

    for (const item of coordinates) {
      if (!isPosition(item)) continue
      if (start === null) start = item
      end = item
    }
  }

  function visit(node: unknown): void {
    if (!isRecord(node)) return

    switch (node.type) {
      case 'FeatureCollection':
        if (Array.isArray(node.features)) {
          for (const feature of node.features) visit(feature)
        }
        break
      case 'Feature':
        visit(node.geometry)
        break
      case 'GeometryCollection':
        if (Array.isArray(node.geometries)) {
          for (const geometry of node.geometries) visit(geometry)
        }
        break
      case 'Point':
        if (isPosition(node.coordinates)) {
          if (start === null) start = node.coordinates
          end = node.coordinates
        }
        break
      case 'MultiPoint':
      case 'LineString':
        visitCoordinates(node.coordinates)
        break
      case 'MultiLineString':
      case 'Polygon':
        if (Array.isArray(node.coordinates)) {
          for (const line of node.coordinates) visitCoordinates(line)
        }
        break
      case 'MultiPolygon':
        if (Array.isArray(node.coordinates)) {
          for (const polygon of node.coordinates) {
            if (!Array.isArray(polygon)) continue
            for (const ring of polygon) visitCoordinates(ring)
          }
        }
        break
    }
  }

  visit(value)
  return start && end ? { start, end } : null
}

// Dibuja el trazado sobre un mapa con una proyección de D3. La proyección se
// ajusta al recorrido para que cualquier ruta, por larga o corta que sea,
// ocupe el ancho disponible; la retícula aporta la referencia geográfica.
function buildMap(geojson: unknown) {
  const geo = toGeoJSON(geojson)
  if (!geo) return null

  try {
    const projection = geoMercator()
    projection.fitExtent(
      [
        [PADDING, PADDING],
        [WIDTH - PADDING, HEIGHT - PADDING],
      ],
      geo,
    )
    projection.clipExtent([
      [0, 0],
      [WIDTH, HEIGHT],
    ])

    const path = geoPath(projection)
    const routePath = path(geo)
    if (!routePath) return null

    const [[west, south], [east, north]] = geoBounds(geo)
    const span = Math.max(east - west, north - south)
    const step = span > 30 ? 10 : span > 10 ? 5 : span > 2 ? 1 : 0.25
    const graticulePath = path(geoGraticule().step([step, step])())

    const endpoints = findEndpoints(geojson)
    const start = endpoints ? projection(endpoints.start) : null
    const end = endpoints ? projection(endpoints.end) : null

    return { routePath, graticulePath, start, end }
  } catch {
    return null
  }
}

// Vista previa cartográfica de la ruta. D3 proyecta el GeoJSON y genera las
// trayectorias SVG del recorrido y de la retícula del mapa.
export function RoutePreview({
  geojson,
  label,
}: {
  geojson: unknown
  label: string
}) {
  const map = useMemo(() => buildMap(geojson), [geojson])

  if (!map) {
    return <p className="routes-preview-empty muted">Sin trazado disponible.</p>
  }

  return (
    <svg
      className="routes-preview"
      viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
      role="img"
      aria-label={`Mapa del trazado de ${label}`}
    >
      <rect
        className="routes-map-background"
        width={WIDTH}
        height={HEIGHT}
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
