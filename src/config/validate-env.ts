const REQUIRED_SECRETS = ['JWT_SECRET', 'DATABASE_URL'] as const;

export interface EnvValidationOptions {
  env?: NodeJS.ProcessEnv;
  requiredKeys?: readonly string[];
}

/**
 * Validates that all required secrets are present and non-empty at startup.
 * Throws immediately so the application fails fast instead of running with
 * undefined or insecure fallback credentials.
 */
export function validateRequiredSecrets(options: EnvValidationOptions = {}): void {
  const env = options.env ?? process.env;
  const keys = options.requiredKeys ?? REQUIRED_SECRETS;

  const missing = keys.filter((key) => {
    const val = env[key];
    return typeof val !== 'string' || val.trim().length === 0;
  });

  if (missing.length > 0) {
    throw new Error(
      `Missing required environment secret(s): ${missing.join(', ')}. Refusing to start.`,
    );
  }
}
