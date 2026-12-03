import { useMemo } from 'react'

type Position = [number, number]

const WIDTH = 320
const HEIGHT = 170
const PADDING = 12

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function toLine(coordinates: unknown): Position[] {
  if (!Array.isArray(coordinates)) return []

  const line: Position[] = []
  for (const item of coordinates) {
    if (!Array.isArray(item) || item.length < 2) continue

    const [longitude, latitude] = item
    if (
      typeof longitude !== 'number' ||
      typeof latitude !== 'number' ||
      !Number.isFinite(longitude) ||
      !Number.isFinite(latitude)
    ) {
      continue
    }

    line.push([longitude, latitude])
  }

  return line
}

// Extrae los trazados de un GeoJSON sin depender de una librería de mapas.
// Se admiten FeatureCollection y las geometrías LineString, MultiLineString y
// GeometryCollection, que son las que puede devolver el catálogo.
function collectLines(value: unknown, lines: Position[][]): void {
  if (!isRecord(value)) return

  switch (value.type) {
    case 'FeatureCollection':
      if (Array.isArray(value.features)) {
        for (const feature of value.features) collectLines(feature, lines)
      }
      break
    case 'Feature':
      collectLines(value.geometry, lines)
      break
    case 'GeometryCollection':
      if (Array.isArray(value.geometries)) {
        for (const geometry of value.geometries) collectLines(geometry, lines)
      }
      break
    case 'LineString': {
      const line = toLine(value.coordinates)
      if (line.length >= 2) lines.push(line)
      break
    }
    case 'MultiLineString':
      if (Array.isArray(value.coordinates)) {
        for (const coordinates of value.coordinates) {
          const line = toLine(coordinates)
          if (line.length >= 2) lines.push(line)
        }
      }
      break
  }
}

// Proyecta las coordenadas geográficas sobre el viewBox del SVG, conservando
// la proporción y centrando el recorrido.
function projectLines(lines: Position[][]): string[] {
  const points = lines.flat()
  if (points.length === 0) return []

  let minLongitude = Infinity
  let maxLongitude = -Infinity
  let minLatitude = Infinity
  let maxLatitude = -Infinity

  for (const [longitude, latitude] of points) {
    minLongitude = Math.min(minLongitude, longitude)
    maxLongitude = Math.max(maxLongitude, longitude)
    minLatitude = Math.min(minLatitude, latitude)
    maxLatitude = Math.max(maxLatitude, latitude)
  }

  const longitudeSpan = Math.max(maxLongitude - minLongitude, 1e-9)
  const latitudeSpan = Math.max(maxLatitude - minLatitude, 1e-9)
  const scale = Math.min(
    (WIDTH - PADDING * 2) / longitudeSpan,
    (HEIGHT - PADDING * 2) / latitudeSpan,
  )
  const offsetX = (WIDTH - longitudeSpan * scale) / 2
  const offsetY = (HEIGHT - latitudeSpan * scale) / 2

  return lines.map((line) =>
    line
      .map(([longitude, latitude]) => {
        const x = offsetX + (longitude - minLongitude) * scale
        const y = offsetY + (maxLatitude - latitude) * scale
        return `${x.toFixed(1)},${y.toFixed(1)}`
      })
      .join(' '),
  )
}

// Vista previa del trazado de una ruta. No sustituye al mapa interactivo de
// fases posteriores, pero permite reconocer la forma del recorrido al elegir.
export function RoutePreview({
  geojson,
  label,
}: {
  geojson: unknown
  label: string
}) {
  const lines = useMemo(() => {
    const collected: Position[][] = []
    collectLines(geojson, collected)
    return projectLines(collected)
  }, [geojson])

  if (lines.length === 0) {
    return <p className="routes-preview-empty muted">Sin trazado disponible.</p>
  }

  return (
    <svg
      className="routes-preview"
      viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
      role="img"
      aria-label={`Trazado de ${label}`}
    >
      {lines.map((points, index) => (
        <polyline className="routes-preview-line" points={points} key={index} />
      ))}
    </svg>
  )
}
