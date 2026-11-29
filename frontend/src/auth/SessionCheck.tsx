import { useState } from 'react'
import { useAuth } from './context'
import type { SessionVerification } from './context'

// Panel de comprobación manual: ejecuta el endpoint protegido por el
// middleware RequireAuth y muestra la respuesta del servidor.
export function SessionCheck() {
  const { verify } = useAuth()
  const [result, setResult] = useState<SessionVerification | null>(null)
  const [checking, setChecking] = useState(false)

  async function handleCheck() {
    setChecking(true)
    try {
      setResult(await verify())
    } finally {
      setChecking(false)
    }
  }

  return (
    <section className="session-check" aria-labelledby="session-check-title">
      <h2 id="session-check-title">Comprobación del middleware</h2>
      <p className="muted">
        Llama a <code>GET /api/auth/verify</code> para comprobar si el servidor
        acepta la sesión y la cuenta sigue existiendo.
      </p>

      <button
        type="button"
        className="btn btn-ghost"
        onClick={() => void handleCheck()}
        disabled={checking}
      >
        {checking ? 'Comprobando…' : 'Comprobar sesión en el servidor'}
      </button>

      {result && (
        <div
          className={`verify-result ${result.ok ? 'verify-ok' : 'verify-error'}`}
          role="status"
        >
          {result.ok ? (
            <>
              <p className="verify-title">
                Sesión válida{' '}
                <span className="verify-status">HTTP {result.status}</span>
              </p>
              <p className="verify-detail">
                authenticated: true · ID {result.user.id}
              </p>
              <p className="verify-detail">
                {result.user.name || 'Sin nombre'} ·{' '}
                {result.user.email || 'Sin correo'}
              </p>
            </>
          ) : (
            <>
              <p className="verify-title">
                Sesión rechazada{' '}
                <span className="verify-status">
                  {result.status ? `HTTP ${result.status}` : 'Sin conexión'}
                </span>
              </p>
              <p className="verify-detail">{result.error}</p>
            </>
          )}
        </div>
      )}

      <p className="verify-hint muted">
        Si cierras sesión y vuelves a comprobar, el endpoint debe responder 401.
      </p>
    </section>
  )
}
