import { useEffect, useState } from 'react'
import { RoutePreview } from './RoutePreview'

type RouteSummary = {
  id: number
  name: string
}

type RouteDetail = RouteSummary & {
  pathGeoJson: unknown
}

// Mapa decorativo de la portada: carga la primera ruta del catálogo para
// mostrar un trazado real junto al texto de presentación, igual que en el
// prototipo.
export function LandingRouteMap() {
  const [detail, setDetail] = useState<RouteDetail | null>(null)
  const [error, setError] = useState(false)

  useEffect(() => {
    const controller = new AbortController()

    async function load() {
      const listResponse = await fetch('/api/routes', {
        credentials: 'include',
        headers: { Accept: 'application/json' },
        signal: controller.signal,
      })
      if (!listResponse.ok) throw new Error('No se pudieron cargar las rutas.')

      const listData = (await listResponse.json()) as {
        routes?: RouteSummary[]
      }
      const first = listData.routes?.[0]
      if (!first) throw new Error('No hay rutas disponibles.')

      const detailResponse = await fetch(`/api/routes/${first.id}`, {
        credentials: 'include',
        headers: { Accept: 'application/json' },
        signal: controller.signal,
      })
      if (!detailResponse.ok) {
        throw new Error('No se pudo cargar el detalle de la ruta.')
      }

      const detailData = (await detailResponse.json()) as {
        route?: RouteDetail
      }
      if (!detailData.route) throw new Error('La ruta no tiene detalle.')

      return detailData.route
    }

    load()
      .then((route) => {
        if (controller.signal.aborted) return
        setDetail(route)
        setError(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        if (err instanceof DOMException && err.name === 'AbortError') return
        console.error('No se pudo cargar el mapa de portada', err)
        setError(true)
      })

    return () => controller.abort()
  }, [])

  return (
    <div className="hero-map-panel">
      <span className="hero-map-label">MAPA</span>
      {detail ? (
        <RoutePreview geojson={detail.pathGeoJson} label={detail.name} />
      ) : (
        <p className="hero-map-empty muted">
          {error ? 'Sin trazado disponible.' : 'Cargando mapa…'}
        </p>
      )}
    </div>
  )
}
