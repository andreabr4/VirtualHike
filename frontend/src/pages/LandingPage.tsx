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
          <h1>Recorre el mundo, paso a paso</h1>
          <p className="lead">
            Inicia sesión con tu cuenta de Google para guardar tu progreso en
            cada ruta y convertir tus pasos diarios en kilómetros.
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
              Continuar con Google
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
          {CONTINENTS.map((continent) => (
            <li key={continent}>{continent}</li>
          ))}
        </ul>
      </section>
    </div>
  )
}
