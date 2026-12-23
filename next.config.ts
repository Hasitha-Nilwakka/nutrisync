import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  /* config options here */
  allowedDevOrigins: ["127.0.0.1", "localhost"],
  experimental: {
    agentFeedback: true,
    agentUpgrade: "security",
    // Long-running AI endpoints (/api/nutrition/recipes/generate,
    // /api/nutrition/meal-plans/generate) exceed Next.js's default 30s proxy
    // timeout. Allow up to 180s before the rewrite proxy aborts the request.
    proxyTimeout: 180_000,
  },
  output : "standalone",
  cacheComponents: true,
  partialPrefetching: true,
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
  async rewrites() {
    const goApiBaseUrl = process.env.GO_API_URL || "http://localhost:8080";
    return {
      beforeFiles: [
        {
          source: "/api/go/:path*",
          destination: `${goApiBaseUrl}/api/auth/:path*`,
        },
        {
          source: "/api/auth/register",
          destination: `${goApiBaseUrl}/api/auth/register`,
        },
        {
          source: "/api/auth/verify",
          destination: `${goApiBaseUrl}/api/auth/verify`,
        },
        {
          source: "/api/auth/login",
          destination: `${goApiBaseUrl}/api/auth/login`,
        },
        {
          source: "/api/auth/refresh",
          destination: `${goApiBaseUrl}/api/auth/refresh`,
        },
        {
          source: "/api/auth/logout",
          destination: `${goApiBaseUrl}/api/auth/logout`,
        },
        {
          source: "/api/auth/session",
          destination: `${goApiBaseUrl}/api/auth/session`,
        },
        {
          source: "/api/auth/consent",
          destination: `${goApiBaseUrl}/api/auth/consent`,
        },
        {
          source: "/api/auth/account",
          destination: `${goApiBaseUrl}/api/auth/account`,
        },
        {
          source: "/api/auth/passwordreset",
          destination: `${goApiBaseUrl}/api/auth/passwordreset`,
        },
        {
          source: "/api/auth/passwordreset/confirm",
          destination: `${goApiBaseUrl}/api/auth/passwordreset/confirm`,
        },
        {
          source: "/api/auth/oauth/google",
          destination: `${goApiBaseUrl}/api/auth/oauth/google`,
        },
        {
          source: "/api/auth/oauth/google/callback",
          destination: `${goApiBaseUrl}/api/auth/oauth/google/callback`,
        },
        {
          source: "/api/auth/oauth/github",
          destination: `${goApiBaseUrl}/api/auth/oauth/github`,
        },
        {
          source: "/api/auth/oauth/github/callback",
          destination: `${goApiBaseUrl}/api/auth/oauth/github/callback`,
        },
        {
          source: "/api/auth/2fa/:path*",
          destination: `${goApiBaseUrl}/api/auth/2fa/:path*`,
        },
        {
          source: "/api/health/:path*",
          destination: `${goApiBaseUrl}/api/health/:path*`,
        },
        {
          source: "/api/nutrition/:path*",
          destination: `${goApiBaseUrl}/api/nutrition/:path*`,
        },
      ],
    };
  },
};

export default nextConfig;
