import {
  geoBounds,
  geoDistance,
  geoGraticule,
  geoInterpolate,
  geoMercator,
  geoPath,
  type GeoPermissibleObjects,
  type GeoProjection,
} from 'd3'

export type Position = [number, number]

export const ROUTE_MAP_WIDTH = 520
export const ROUTE_MAP_HEIGHT = 260
export const ROUTE_MAP_PADDING = 18

export type RouteMap = {
  routePath: string
  graticulePath: string | null
  start: [number, number] | null
  end: [number, number] | null
  projection: GeoProjection
  lines: Position[][]
}

export type RouteLocation = {
  position: Position
  walkedLines: Position[][]
}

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
export function toGeoJSON(value: unknown): GeoPermissibleObjects | null {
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

// Recorre el GeoJSON en el mismo orden en que se guardó para extraer las
// secuencias de coordenadas del recorrido. Esa continuidad es la que permite
// situar el avatar a una distancia concreta del inicio.
export function extractLines(value: unknown): Position[][] {
  const lines: Position[][] = []

  function addCoordinates(coordinates: unknown): void {
    if (!Array.isArray(coordinates)) return

    const line = coordinates.filter(isPosition)
    if (line.length > 0) lines.push(line)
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
      case 'LineString':
        addCoordinates(node.coordinates)
        break
      case 'MultiLineString':
      case 'Polygon':
        if (Array.isArray(node.coordinates)) {
          for (const line of node.coordinates) addCoordinates(line)
        }
        break
      case 'MultiPolygon':
        if (Array.isArray(node.coordinates)) {
          for (const polygon of node.coordinates) {
            if (!Array.isArray(polygon)) continue
            for (const ring of polygon) addCoordinates(ring)
          }
        }
        break
    }
  }

  visit(value)
  return lines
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
export function buildRouteMap(
  geojson: unknown,
  width = ROUTE_MAP_WIDTH,
  height = ROUTE_MAP_HEIGHT,
  padding = ROUTE_MAP_PADDING,
): RouteMap | null {
  const geo = toGeoJSON(geojson)
  if (!geo) return null

  try {
    const projection = geoMercator()
    projection.fitExtent(
      [
        [padding, padding],
        [width - padding, height - padding],
      ],
      geo,
    )
    projection.clipExtent([
      [0, 0],
      [width, height],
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

    return {
      routePath,
      graticulePath: graticulePath ?? null,
      start: start ?? null,
      end: end ?? null,
      projection,
      lines: extractLines(geojson),
    }
  } catch {
    return null
  }
}

type PathSegment = {
  lineIndex: number
  pointIndex: number
  from: Position
  to: Position
  length: number
}

// Localiza el punto del trazado que corresponde a una fracción del recorrido,
// de 0 (inicio) a 1 (llegada), y devuelve además el tramo ya completado para
// dibujarlo diferenciado sobre el mapa.
export function locateOnRoute(
  lines: Position[][],
  fraction: number,
): RouteLocation | null {
  const nonEmpty = lines.filter((line) => line.length > 0)
  if (nonEmpty.length === 0) return null

  const segments: PathSegment[] = []
  let total = 0

  for (let lineIndex = 0; lineIndex < nonEmpty.length; lineIndex++) {
    const line = nonEmpty[lineIndex]
    for (let pointIndex = 0; pointIndex < line.length - 1; pointIndex++) {
      const from = line[pointIndex]
      const to = line[pointIndex + 1]
      const length = geoDistance(from, to)
      segments.push({ lineIndex, pointIndex, from, to, length })
      total += length
    }
  }

  const first = nonEmpty[0][0]
  if (segments.length === 0 || total <= 0) {
    return { position: first, walkedLines: [[first]] }
  }

  const clamped = Math.min(1, Math.max(0, fraction))
  const target = clamped * total

  if (target >= total) {
    const lastLine = nonEmpty[nonEmpty.length - 1]
    return {
      position: lastLine[lastLine.length - 1],
      walkedLines: nonEmpty.map((line) => [...line]),
    }
  }

  let travelled = 0
  for (const segment of segments) {
    const next = travelled + segment.length
    if (target <= next) {
      const ratio =
        segment.length > 0
          ? Math.min(1, Math.max(0, (target - travelled) / segment.length))
          : 0
      const position: Position =
        ratio <= 0
          ? segment.from
          : ratio >= 1
            ? segment.to
            : (geoInterpolate(segment.from, segment.to)(ratio) as Position)

      const walkedLines: Position[][] = []
      for (let index = 0; index < segment.lineIndex; index++) {
        if (nonEmpty[index].length > 1) {
          walkedLines.push([...nonEmpty[index]])
        }
      }

      const currentLine = nonEmpty[segment.lineIndex]
      const walkedLine = currentLine.slice(0, segment.pointIndex + 1)
      if (ratio > 0) walkedLine.push(position)
      walkedLines.push(walkedLine)

      return { position, walkedLines }
    }
    travelled = next
  }

  const lastLine = nonEmpty[nonEmpty.length - 1]
  return {
    position: lastLine[lastLine.length - 1],
    walkedLines: nonEmpty.map((line) => [...line]),
  }
}
