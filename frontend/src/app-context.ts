import { createContext, useContext } from 'react'
import type { BootstrapData } from './types'

export interface AppToast {
  success: (message: string) => void
  error: (error: unknown) => void
  info: (message: string) => void
}

export interface AppContextValue {
  bootstrap: BootstrapData | null
  loading: boolean
  bootError: string | null
  refresh: () => Promise<void>
  refreshKey: number
  can: (permission: string) => boolean
  toast: AppToast
}

export const AppContext = createContext<AppContextValue | null>(null)

export function useApp(): AppContextValue {
  const value = useContext(AppContext)
  if (!value) throw new Error('useApp must be used inside AppProvider')
  return value
}
