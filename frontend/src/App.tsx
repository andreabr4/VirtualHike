import { useEffect, useState } from 'react'
import heroImg from './assets/hero.png'
import { useAuth } from './auth/context'
import { SessionCheck } from './auth/SessionCheck'
import { HealthSummary } from './health/HealthSummary'
import { RoutesSection } from './routes/RoutesSection'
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

function initials(name: string, email: string): string {
  const source = name.trim() || email.trim()
  if (!source) return 'VH'

  return source
    .split(/\s+/)
    .slice(0, 2)
    .map((part) => part.charAt(0).toUpperCase())
    .join('')
}

function App() {
  const { user, loading, error, login, logout } = useAuth()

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
        <span className="brand">
          <span className="brand-mark" aria-hidden="true">
            ⛰
          </span>
          VirtualHike
        </span>

        {user && (
          <div className="session">
            <span className="session-name">{user.name || user.email}</span>
            <button
              type="button"
              className="btn btn-ghost"
              onClick={() => void logout()}
            >
              Cerrar sesión
            </button>
          </div>
        )}
      </header>

      <main className="content">
        <img
          src={heroImg}
          className="hero-image"
          alt=""
          width="170"
          height="179"
        />

        <h1>Recorre el mundo, paso a paso</h1>
        <p className="lead">
          Inicia sesión con tu cuenta de Google para guardar tu progreso en cada
          ruta.
        </p>

        {(authError || error) && (
          <p className="alert" role="alert">
            {authError ?? error}
          </p>
        )}

        <section className="card">
          {loading ? (
            <p className="muted">Comprobando tu sesión…</p>
          ) : user ? (
            <div className="profile">
              {user.avatarUrl ? (
                <img
                  className="avatar"
                  src={user.avatarUrl}
                  alt={`Foto de perfil de ${user.name || user.email}`}
                  referrerPolicy="no-referrer"
                />
              ) : (
                <span className="avatar avatar-fallback" aria-hidden="true">
                  {initials(user.name, user.email)}
                </span>
              )}

              <div className="profile-data">
                <p className="profile-name">{user.name || 'Senderista'}</p>
                <p className="profile-email">{user.email}</p>
              </div>
            </div>
          ) : (
            <>
              <p className="muted">
                Aún no has iniciado sesión. Conecta tu cuenta para empezar a
                caminar.
              </p>
              <button type="button" className="btn btn-google" onClick={login}>
                <svg
                  viewBox="0 0 48 48"
                  className="google-icon"
                  aria-hidden="true"
                >
                  <path
                    fill="#EA4335"
                    d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.16C12.43 13.72 17.74 9.5 24 9.5z"
                  />
                  <path
                    fill="#4285F4"
                    d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z"
                  />
                  <path
                    fill="#FBBC05"
                    d="M10.53 28.59A14.5 14.5 0 0 1 9.77 24c0-1.59.27-3.13.76-4.59l-7.98-6.16A23.94 23.94 0 0 0 0 24c0 3.88.93 7.54 2.56 10.78l7.97-6.19z"
                  />
                  <path
                    fill="#34A853"
                    d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.46-9.88l-7.97 6.19C6.51 42.62 14.62 48 24 48z"
                  />
                </svg>
                Continuar con Google
              </button>
            </>
          )}
        </section>

        <HealthSummary key={user?.id ?? 'guest'} />

        <RoutesSection key={user?.id ?? 'guest'} />

        <SessionCheck />
      </main>
    </div>
  )
}

export default App
