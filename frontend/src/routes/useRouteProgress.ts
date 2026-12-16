import { useEffect, useState } from 'react'
import { fetchRouteProgress, type RouteProgressData } from './api'

export function useRouteProgress() {
  const [progress, setProgress] = useState<RouteProgressData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    const controller = new AbortController()

    fetchRouteProgress(controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return
        setProgress(data)
        setError(null)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('No se pudo cargar el progreso de la ruta', err)
        setProgress(null)
        setError(
          err instanceof Error
            ? err.message
            : 'No se pudo cargar el progreso de la ruta.',
        )
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })

    return () => controller.abort()
  }, [reloadKey])

  function reload() {
    setLoading(true)
    setError(null)
    setReloadKey((key) => key + 1)
  }

  return { progress, loading, error, reload }
}
