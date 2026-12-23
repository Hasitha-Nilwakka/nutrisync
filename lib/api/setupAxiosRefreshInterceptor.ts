import axios, { type InternalAxiosRequestConfig } from "axios"

interface RetryableRequestConfig extends InternalAxiosRequestConfig {
  _retry?: boolean
}

const EXCLUDED_REFRESH_PATHS = [
  "/api/auth/login",
  "/api/auth/register",
  "/api/auth/refresh",
  "/api/auth/logout",
  "/api/auth/passwordreset",
  "/api/auth/2fa/login-verify",
]

export function shouldAttemptTokenRefresh(
  requestUrl: string | undefined,
  statusCode: number | undefined,
  alreadyRetried: boolean | undefined
): boolean {
  if (statusCode !== 401 || alreadyRetried || !requestUrl) {
    return false
  }

  return !EXCLUDED_REFRESH_PATHS.some((excludedPath) =>
    requestUrl.includes(excludedPath)
  )
}

const REFRESH_LOCK_NAME = "nutrisync-auth-refresh"
const LAST_REFRESH_STORAGE_KEY = "nutrisync_last_refresh_at"
const RECENT_CROSS_TAB_REFRESH_WINDOW_MS = 5_000

let inFlightRefreshPromise: Promise<boolean> | null = null
let interceptorInstalled = false

function readLastCrossTabRefreshTimestamp(): number {
  try {
    const raw = window.localStorage.getItem(LAST_REFRESH_STORAGE_KEY)
    const parsed = raw ? Number(raw) : 0
    return Number.isFinite(parsed) ? parsed : 0
  } catch {
    return 0
  }
}

function recordCrossTabRefreshTimestamp(timestampMs: number): void {
  try {
    window.localStorage.setItem(LAST_REFRESH_STORAGE_KEY, String(timestampMs))
  } catch {
    // Ignore storage quota or private-mode access errors.
  }
}

async function performCoordinatedTokenRefresh(startedAtMs: number): Promise<boolean> {
  const runRefresh = async (): Promise<boolean> => {
    // If another tab completed a refresh while this tab waited for the lock, reuse those fresh cookies.
    const lastRefreshAt = readLastCrossTabRefreshTimestamp()
    if (
      lastRefreshAt >= startedAtMs ||
      Date.now() - lastRefreshAt < RECENT_CROSS_TAB_REFRESH_WINDOW_MS
    ) {
      return true
    }

    try {
      await axios.post("/api/auth/refresh", {}, { withCredentials: true })
      recordCrossTabRefreshTimestamp(Date.now())
      return true
    } catch {
      return false
    }
  }

  if (typeof navigator !== "undefined" && navigator.locks?.request) {
    return navigator.locks.request(REFRESH_LOCK_NAME, runRefresh)
  }
  return runRefresh()
}

function executeSingleFlightRefresh(): Promise<boolean> {
  if (inFlightRefreshPromise) {
    return inFlightRefreshPromise
  }

  const startedAtMs = Date.now()
  inFlightRefreshPromise = performCoordinatedTokenRefresh(startedAtMs).finally(() => {
    inFlightRefreshPromise = null
  })

  return inFlightRefreshPromise
}

export function installAxiosRefreshInterceptor(): void {
  if (interceptorInstalled || typeof window === "undefined") {
    return
  }
  interceptorInstalled = true

  axios.interceptors.response.use(
    (response) => response,
    async (error: unknown) => {
      if (!axios.isAxiosError(error) || !error.config) {
        return Promise.reject(error)
      }

      const originalConfig = error.config as RetryableRequestConfig
      if (
        !shouldAttemptTokenRefresh(
          originalConfig.url,
          error.response?.status,
          originalConfig._retry
        )
      ) {
        return Promise.reject(error)
      }

      originalConfig._retry = true
      const refreshed = await executeSingleFlightRefresh()
      if (!refreshed) {
        return Promise.reject(error)
      }

      return axios.request(originalConfig)
    }
  )
}
