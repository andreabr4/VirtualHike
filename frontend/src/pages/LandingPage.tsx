import { Navigate } from 'react-router'
import { useAuth } from '../auth/context'
import { LandingRouteMap } from '../routes/LandingRouteMap'

const STEPS = [
  {
    number: '01',
    title: 'Conecta tu cuenta',
    description:
      'Inicia sesión con Google y autoriza la lectura de tu actividad.',
  },
  {
    number: '02',
    title: 'Elige una ruta',
    description:
      'Cinco recorridos, uno por continente. Solo una ruta activa a la vez.',
  },
  {
    number: '03',
    title: 'Camina y avanza',
    description: 'Tus pasos se convierten en kilómetros y mueven tu avatar.',
  },
]

const CONTINENTS = ['África', 'América', 'Asia', 'Europa', 'Oceanía']

function ContinentIcon({ index }: { index: number }) {
  switch (index) {
    case 0:
      return (
        <svg
          className="continent-icon"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="m2 19 6-10 4 6 3-4 5 8H2Z" />
        </svg>
      )
    case 1:
      return (
        <svg
          className="continent-icon"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M12 3 6 11h4l-3 5h10l-3-5h4L12 3Z" />
          <path d="M12 16v4" />
        </svg>
      )
    case 2:
      return (
        <svg
          className="continent-icon"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <circle cx="12" cy="12" r="9" />
          <path d="m15 9-2 4-4 2 2-4 4-2Z" />
        </svg>
      )
    case 3:
      return (
        <svg
          className="continent-icon"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="m3 19 6-10 4 6 3-4 5 8H3Z" />
          <circle cx="17" cy="6" r="1.5" fill="currentColor" />
        </svg>
      )
    default:
      return (
        <svg
          className="continent-icon"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M3 8c2-2 4-2 6 0s4 2 6 0 4-2 6 0" />
          <path d="M3 13c2-2 4-2 6 0s4 2 6 0 4-2 6 0" />
          <path d="M3 18c2-2 4-2 6 0s4 2 6 0 4-2 6 0" />
        </svg>
      )
  }
}

// Portada pública. Tras iniciar sesión, Google vuelve a "/" y esta pantalla
// redirige al avance de la ruta activa.
export function LandingPage({ authError }: { authError: string | null }) {
  const { user, loading, error, login } = useAuth()

  if (user) {
    return <Navigate to="/ruta" replace />
  }

  return (
    <div className="landing-page">
      <section className="landing-hero" id="inicio">
        <div className="hero-copy">
          <h1>Tus pasos dibujan el mundo.</h1>
          <p className="lead">
            Virtual Hike convierte tu actividad diaria en un recorrido virtual
            por cinco rutas emblemáticas, una por continente.
          </p>

          {(authError || error) && (
            <p className="alert" role="alert">
              {authError ?? error}
            </p>
          )}

          {loading ? (
            <p className="muted">Comprobando tu sesión…</p>
          ) : (
            <button
              type="button"
              className="btn btn-primary hero-cta"
              onClick={login}
            >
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
              Entrar con Google
            </button>
          )}
        </div>

        <LandingRouteMap />
      </section>

      <section className="steps-section" aria-label="Cómo funciona">
        <ol className="steps-grid">
          {STEPS.map((step) => (
            <li className="step-card" key={step.number}>
              <span className="step-number">{step.number}</span>
              <div>
                <h2>{step.title}</h2>
                <p className="muted">{step.description}</p>
              </div>
            </li>
          ))}
        </ol>
      </section>

      <section
        className="continents-section"
        aria-labelledby="continents-title"
      >
        <p className="continents-title" id="continents-title">
          Cinco continentes, cinco retos
        </p>
        <ul className="continents-list">
          {CONTINENTS.map((continent, index) => (
            <li key={continent}>
              <ContinentIcon index={index} />
              <span>{continent}</span>
            </li>
          ))}
        </ul>
      </section>
    </div>
  )
}
