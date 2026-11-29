import { useCallback, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { AuthContext } from './context'
import type { SessionVerification, User } from './context'

const ME_ENDPOINT = '/api/auth/me'
const LOGOUT_ENDPOINT = '/api/auth/logout'
const LOGIN_ENDPOINT = '/api/auth/google/login'
const RECONNECT_ENDPOINT = '/api/auth/google/login?force=1'
const VERIFY_ENDPOINT = '/api/auth/verify'

// Extrae el mensaje de error que devuelve el backend. Si el cuerpo no es
// JSON, usa el código HTTP como texto de respaldo.
async function readErrorMessage(response: Response): Promise<string> {
  try {
    const data = (await response.json()) as { error?: string }
    if (data.error) {
      return data.error
    }
  } catch {
    // El cuerpo no era JSON; se usa el mensaje de respaldo.
  }

  return `El servidor respondió ${response.status}.`
}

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

  // Fuerza de nuevo la pantalla de consentimiento de Google. Se usa cuando
  // el usuario ha revocado el acceso a Google Health o no concedió el
  // permiso de actividad en el primer inicio de sesión.
  const reconnect = useCallback(() => {
    window.location.assign(RECONNECT_ENDPOINT)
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

  // Llama al endpoint protegido /api/auth/verify para comprobar desde la UI
  // que el middleware del servidor acepta la sesión actual.
  const verify = useCallback(async (): Promise<SessionVerification> => {
    try {
      const response = await fetch(VERIFY_ENDPOINT, {
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })

      if (!response.ok) {
        if (response.status === 401) {
          setUser(null)
        }
        return {
          ok: false,
          status: response.status,
          error: await readErrorMessage(response),
        }
      }

      const data = (await response.json()) as {
        authenticated: boolean
        user: User
      }
      setUser(data.user)
      return { ok: true, status: response.status, user: data.user }
    } catch (err) {
      console.error('No se pudo verificar la sesión', err)
      return {
        ok: false,
        status: 0,
        error: 'No se pudo contactar con el servidor.',
      }
    }
  }, [])

  const value = useMemo(
    () => ({ user, loading, error, login, reconnect, logout, refresh, verify }),
    [user, loading, error, login, reconnect, logout, refresh, verify],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}
