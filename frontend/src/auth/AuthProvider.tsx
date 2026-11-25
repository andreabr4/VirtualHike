import { useCallback, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { AuthContext } from './context'
import type { User } from './context'

const ME_ENDPOINT = '/api/auth/me'
const LOGOUT_ENDPOINT = '/api/auth/logout'
const LOGIN_ENDPOINT = '/api/auth/google/login'

// Consulta la sesión actual. Devuelve null si no hay sesión (401).
async function fetchCurrentUser(): Promise<User | null> {
  const response = await fetch(ME_ENDPOINT, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  })

  if (response.status === 401) {
    return null
  }

  if (!response.ok) {
    throw new Error(`El servidor respondió ${response.status}`)
  }

  return (await response.json()) as User
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const refresh = useCallback(async () => {
    try {
      setUser(await fetchCurrentUser())
      setError(null)
    } catch (err) {
      console.error('No se pudo comprobar la sesión', err)
      setUser(null)
      setError('No se pudo comprobar la sesión con el servidor.')
    }
  }, [])

  // Comprobación inicial de la sesión al cargar la aplicación.
  useEffect(() => {
    let cancelled = false

    fetchCurrentUser()
      .then((currentUser) => {
        if (cancelled) return
        setUser(currentUser)
        setError(null)
      })
      .catch((err: unknown) => {
        console.error('No se pudo comprobar la sesión', err)
        if (cancelled) return
        setUser(null)
        setError('No se pudo comprobar la sesión con el servidor.')
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [])

  // El login es una navegación de nivel superior (no fetch) para que Google
  // pueda redirigir de vuelta al navegador y se envíen las cookies.
  const login = useCallback(() => {
    window.location.assign(LOGIN_ENDPOINT)
  }, [])

  const logout = useCallback(async () => {
    try {
      await fetch(LOGOUT_ENDPOINT, {
        method: 'POST',
        credentials: 'include',
      })
    } finally {
      setUser(null)
    }
  }, [])

  const value = useMemo(
    () => ({ user, loading, error, login, logout, refresh }),
    [user, loading, error, login, logout, refresh],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}
