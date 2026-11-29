import { createContext, useContext } from 'react'

export type User = {
  id: number
  email: string
  name: string
  avatarUrl: string
}

export type SessionVerification =
  | { ok: true; status: number; user: User }
  | { ok: false; status: number; error: string }

export type AuthContextValue = {
  user: User | null
  loading: boolean
  error: string | null
  login: () => void
  reconnect: () => void
  logout: () => Promise<void>
  refresh: () => Promise<void>
  verify: () => Promise<SessionVerification>
}

export const AuthContext = createContext<AuthContextValue | null>(null)

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext)
  if (!context) {
    throw new Error('useAuth debe usarse dentro de <AuthProvider>')
  }
  return context
}
