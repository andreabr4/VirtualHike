import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import {
  BrowserRouter,
  Link,
  Navigate,
  NavLink,
  Route,
  Routes,
} from 'react-router'
import { useAuth } from './auth/context'
import { initials } from './auth/initials'
import { ActiveRoutePage } from './pages/ActiveRoutePage'
import { CompletedRoutePage } from './pages/CompletedRoutePage'
import { LandingPage } from './pages/LandingPage'
import { RoutesPage } from './pages/RoutesPage'
import { StatsPage } from './pages/StatsPage'
import './auth.css'

const AUTH_ERROR_MESSAGES: Record<string, string> = {
  cancelled: 'Has cancelado el inicio de sesión con Google.',
  invalid_state: 'La sesión de autenticación ha caducado. Inténtalo de nuevo.',
  invalid_request:
    'Google no ha devuelto la información necesaria. Inténtalo de nuevo.',
  exchange_failed:
    'No se ha podido validar la cuenta con Google. Inténtalo de nuevo.',
  invalid_token: 'No se ha podido verificar tu identidad con Google.',
  email_not_verified: 'Tu correo de Google no está verificado.',
  server_error: 'Ha ocurrido un error en el servidor. Inténtalo más tarde.',
  not_configured:
    'El inicio de sesión con Google no está configurado en el servidor.',
}

function RequireUser({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth()

  if (loading) {
    return (
      <p className="page-message muted" role="status">
        Comprobando tu sesión…
      </p>
    )
  }

  if (!user) {
    return <Navigate to="/" replace />
  }

  return <>{children}</>
}

function AppLayout() {
  const { user, logout } = useAuth()

  // El callback de Google nos devuelve a /?auth=error&reason=... Mostramos el
  // motivo en el primer render y limpiamos la URL después.
  const [authError] = useState<string | null>(() => {
    const params = new URLSearchParams(window.location.search)
    if (params.get('auth') !== 'error') return null

    const reason = params.get('reason') ?? ''
    return (
      AUTH_ERROR_MESSAGES[reason] ??
      'No se ha podido iniciar sesión. Inténtalo de nuevo.'
    )
  })

  useEffect(() => {
    const params = new URLSearchParams(window.location.search)
    if (params.get('auth') !== 'error') return

    params.delete('auth')
    params.delete('reason')
    const query = params.toString()
    window.history.replaceState(
      {},
      '',
      `${window.location.pathname}${query ? `?${query}` : ''}${window.location.hash}`,
    )
  }, [])

  return (
    <div className="page">
      <header className="site-header">
        <div className="site-header-inner">
          <Link
            className="brand"
            to={user ? '/rutas' : '/'}
            aria-label="Virtual Hike, inicio"
          >
            <span className="brand-mark" aria-hidden="true">
              <svg
                viewBox="0 0 24 24"
                width="20"
                height="20"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="m3 19 6-10 4 6 2-3 6 7H3Z" />
                <circle cx="17" cy="6" r="1.5" fill="currentColor" />
              </svg>
            </span>
            <span className="brand-name">Virtual Hike</span>
          </Link>

          {user && (
            <nav className="site-nav" aria-label="Navegación principal">
              <NavLink
                className={({ isActive }) =>
                  `site-nav-link${isActive ? ' site-nav-link-active' : ''}`
                }
                to="/rutas"
              >
                Rutas
              </NavLink>
              <NavLink
                className={({ isActive }) =>
                  `site-nav-link${isActive ? ' site-nav-link-active' : ''}`
                }
                to="/estadisticas"
              >
                Estadísticas
              </NavLink>
              {user.avatarUrl ? (
                <img
                  className="session-avatar"
                  src={user.avatarUrl}
                  alt={`Foto de perfil de ${user.name || user.email}`}
                  referrerPolicy="no-referrer"
                />
              ) : (
                <span
                  className="session-avatar session-avatar-fallback"
                  aria-hidden="true"
                >
                  {initials(user.name, user.email)}
                </span>
              )}
              <button
                type="button"
                className="btn btn-ghost session-logout"
                onClick={() => void logout()}
              >
                Cerrar sesión
              </button>
            </nav>
          )}
        </div>
      </header>

      <main className="content">
        <Routes>
          <Route path="/" element={<LandingPage authError={authError} />} />
          <Route path="/rutas" element={<RoutesPage />} />
          <Route
            path="/ruta"
            element={
              <RequireUser>
                <ActiveRoutePage />
              </RequireUser>
            }
          />
          <Route
            path="/estadisticas"
            element={
              <RequireUser>
                <StatsPage />
              </RequireUser>
            }
          />
          <Route
            path="/completada"
            element={
              <RequireUser>
                <CompletedRoutePage />
              </RequireUser>
            }
          />
          <Route
            path="*"
            element={<Navigate to={user ? '/rutas' : '/'} replace />}
          />
        </Routes>
      </main>
    </div>
  )
}

function App() {
  return (
    <BrowserRouter>
      <AppLayout />
    </BrowserRouter>
  )
}

export default App
