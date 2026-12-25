import { useCallback, useEffect, useRef, useState } from 'react'
import { errorText } from './api'
import { useApp } from './app-context'

export interface LoadState<T> {
  data: T | null
  loading: boolean
  error: string | null
  reload: () => Promise<void>
}

/** Fetch data and refetch on the global SSE refresh counter. The loader closure
 *  is intentionally not a dependency; pass every input in deps explicitly. */
export function useLoad<T>(loader: () => Promise<T>, deps: unknown[], skip = false): LoadState<T> {
  const { refreshKey } = useApp()
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(!skip)
  const [error, setError] = useState<string | null>(null)
  const token = useRef(0)

  const run = useCallback(async () => {
    if (skip) return
    const my = ++token.current
    setLoading(true)
    try {
      const result = await loader()
      if (my === token.current) {
        setData(result)
        setError(null)
      }
    } catch (e) {
      if (my === token.current) setError(errorText(e))
    } finally {
      if (my === token.current) setLoading(false)
    }
  }, [...deps, refreshKey, skip])

  useEffect(() => {
    void run()
    return () => { token.current += 1 }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run])

  return { data, loading, error, reload: run }
}
