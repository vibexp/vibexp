import { BookOpen, KeyRound, Moon, Save, Sun, Users } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { BrandLogo } from '@/features/site-info/BrandLogo'
import { PoweredBy } from '@/features/site-info/PoweredBy'
import { useBrandLockup } from '@/features/site-info/useBrandLockup'
import { useSiteInfo } from '@/features/site-info/useSiteInfo'
import { useTheme } from '@/lib/theme'
import { cn } from '@/lib/utils'

import { STORAGE_KEYS } from '../../constants/storageKeys'
import { useAuth } from '../../contexts/AuthContext'
import { useAnalytics } from '../../hooks/useAnalytics'
import type {
  AuthProvider,
  ProvidersResponse,
} from '../../services/authService'
import { authService } from '../../services/authService'
import { environmentService } from '../../services/environmentService'
import { setupService } from '../../services/setupService'
import { hardRedirect } from '../../utils/navigation'
import {
  consumeReturnTo,
  sanitizeReturnTo,
  stashReturnTo,
} from '../../utils/returnTo'
import { sessionStore } from '../../utils/storage'
import { DevLogin } from './DevLogin'
import { PasswordSignInForm } from './PasswordSignInForm'

const CURRENT_YEAR = new Date().getFullYear()

function GoogleIcon({ className }: Readonly<{ className?: string }>) {
  return (
    <svg
      className={className}
      width="18"
      height="18"
      viewBox="0 0 18 18"
      aria-hidden="true"
    >
      <path
        d="M16.51 8H8.98v3h4.3c-.18 1-.74 1.48-1.6 2.04v2.01h2.6a7.8 7.8 0 002.38-5.88c0-.57-.05-.66-.15-1.18z"
        fill="#4285F4"
      />
      <path
        d="M8.98 17c2.16 0 3.97-.72 5.3-1.94l-2.6-2.04a4.8 4.8 0 01-7.18-2.54H1.83v2.07A8 8 0 008.98 17z"
        fill="#34A853"
      />
      <path
        d="M4.5 10.48a4.8 4.8 0 010-3.05V5.36H1.83a8 8 0 000 7.18l2.67-2.06z"
        fill="#FBBC05"
      />
      <path
        d="M8.98 4.18c1.17 0 2.23.4 3.06 1.2l2.3-2.3A8 8 0 001.83 5.36L4.5 7.43a4.77 4.77 0 014.48-3.25z"
        fill="#EA4335"
      />
    </svg>
  )
}

function GitHubIcon({ className }: Readonly<{ className?: string }>) {
  return (
    <svg
      className={className}
      width="18"
      height="18"
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
    >
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0016 8c0-4.42-3.58-8-8-8z" />
    </svg>
  )
}

// ProviderIcon renders a recognizable mark per known provider, falling back to
// a generic key icon so a newly-added or generic (OIDC) provider still renders.
function ProviderIcon({ name }: Readonly<{ name: string }>) {
  if (name === 'google') return <GoogleIcon />
  if (name === 'github') return <GitHubIcon />
  return <KeyRound className="h-4 w-4" />
}

/**
 * The instance's lockup: its logo and the name `useBrandLockup` pairs with it.
 * A company's own logo with no company name stands alone; the VibeXP mark is
 * always named, and hidden from assistive technology when it is.
 */
function Brand() {
  const { logo, name, markIsDecorative } = useBrandLockup()
  return (
    <div className="inline-flex items-center gap-2.5">
      <BrandLogo size={36} source={logo} decorative={markIsDecorative} />
      {name !== null && (
        <span className="text-base font-bold tracking-tight">{name}</span>
      )}
    </div>
  )
}

function ThemeToggle() {
  const { resolvedTheme, setTheme } = useTheme()
  const isDark = resolvedTheme === 'dark'
  return (
    <Button
      variant="ghost"
      size="icon"
      onClick={() => {
        setTheme(isDark ? 'light' : 'dark')
      }}
      className="text-muted-foreground hover:text-foreground h-9 w-9"
      aria-label={isDark ? 'Switch to light mode' : 'Switch to dark mode'}
      title={isDark ? 'Light mode' : 'Dark mode'}
    >
      {isDark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
    </Button>
  )
}

// The loop, in order: read, write back, compound for the team.
const PITCH_BULLETS = [
  {
    icon: BookOpen,
    title: 'Read before every task',
    description:
      "Your AI tools pull the team's prompts, rules and memory before they start.",
  },
  {
    icon: Save,
    title: 'Written back as it works',
    description:
      'Lessons, memory and artifacts are saved by the AI, not by hand.',
  },
  {
    icon: Users,
    title: 'One workspace for the whole team',
    description:
      'Every session makes the next one richer, for everyone. Free, open source, self-hostable.',
  },
] as const

/** The host of an http(s) URL, for display as a link label. */
function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

const LEGAL_LINK_CLASS =
  'text-foreground border-border hover:border-foreground border-b transition-colors'

/**
 * The "By continuing, you agree to ..." line. It names only the documents the
 * instance has configured, and renders nothing when it has configured neither.
 */
function LegalLine() {
  const { terms_url, privacy_url } = useSiteInfo()
  if (terms_url === null && privacy_url === null) return null

  const terms = terms_url !== null && (
    <a
      href={terms_url}
      target="_blank"
      rel="noopener noreferrer"
      className={LEGAL_LINK_CLASS}
    >
      Terms
    </a>
  )
  const privacy = privacy_url !== null && (
    <a
      href={privacy_url}
      target="_blank"
      rel="noopener noreferrer"
      className={LEGAL_LINK_CLASS}
    >
      Privacy Policy
    </a>
  )

  return (
    <p className="text-muted-foreground mt-6 text-center text-xs leading-relaxed">
      By continuing, you agree to our {terms}
      {terms && privacy ? ' and ' : null}
      {privacy}
      {'.'}
    </p>
  )
}

interface SignInFooterProps {
  className?: string
  /** Also credit the product, where the pitch panel's own credit is hidden. */
  showPoweredBy?: boolean
}

/** The copyright / website / support row. */
function SignInFooter({
  className,
  showPoweredBy = false,
}: Readonly<SignInFooterProps>) {
  const { displayName, website, supportHref } = useSiteInfo()
  return (
    <div
      data-testid="sign-in-footer"
      className={cn(
        'text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-2 text-xs',
        className
      )}
    >
      <span>
        © {CURRENT_YEAR} {displayName}
      </span>
      {website !== null && (
        <a href={website} className="hover:text-foreground transition-colors">
          {hostOf(website)}
        </a>
      )}
      {supportHref !== null && (
        <a
          href={supportHref}
          className="hover:text-foreground transition-colors"
        >
          support
        </a>
      )}
      {showPoweredBy && <PoweredBy />}
    </div>
  )
}

function PitchPanel() {
  const { hasCompanyBranding } = useSiteInfo()
  return (
    <div
      data-testid="sign-in-pitch"
      className="bg-muted relative hidden flex-col overflow-hidden border-r p-10 lg:flex lg:p-14"
    >
      {/* Subtle dot grid backdrop */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 opacity-60 dark:opacity-50"
        style={{
          backgroundImage:
            'radial-gradient(circle at 1px 1px, var(--border) 1px, transparent 0)',
          backgroundSize: '28px 28px',
          maskImage:
            'radial-gradient(ellipse at top right, black, transparent 70%)',
          WebkitMaskImage:
            'radial-gradient(ellipse at top right, black, transparent 70%)',
        }}
      />

      {/* The pitch below is VibeXP's own, so on a branded instance the
          company leads from the card and the product is credited here. */}
      <div className="relative z-10">
        {hasCompanyBranding ? <PoweredBy /> : <Brand />}
      </div>

      {/* The pitch sits in the middle of the room between the lockup and the
          footer; its padding keeps it clear of both on a short window. */}
      <div
        data-testid="sign-in-pitch-body"
        className="relative z-10 flex max-w-md flex-1 flex-col justify-center py-8"
      >
        <h2 className="text-3xl leading-tight font-bold tracking-tight">
          One shared brain for all your AI.
        </h2>
        <p className="text-muted-foreground mt-3 max-w-sm text-sm leading-relaxed">
          Your prompts, rules, memory and artifacts in one place every AI tool
          plugs into. Claude Code, Cursor, VS Code and any MCP-compatible tool
          read from it and write back, so your AI never starts from scratch.
        </p>
        <div className="mt-8 flex flex-col gap-4">
          {PITCH_BULLETS.map(({ icon: Icon, title, description }) => (
            <div key={title} className="flex items-start gap-3">
              <div className="bg-card border-border text-foreground grid h-8 w-8 shrink-0 place-items-center rounded-lg border">
                <Icon className="h-3.5 w-3.5" />
              </div>
              <div className="text-sm">
                <div className="font-semibold">{title}</div>
                <div className="text-muted-foreground text-xs leading-relaxed">
                  {description}
                </div>
              </div>
            </div>
          ))}
        </div>
      </div>

      <SignInFooter className="relative z-10" />
    </div>
  )
}

/** The "or" between two ways to sign in; only rendered between two. */
function OrDivider() {
  return (
    <div className="text-muted-foreground my-5 flex items-center gap-3 text-xs tracking-wider uppercase">
      <div className="bg-border h-px flex-1" />
      <span>or</span>
      <div className="bg-border h-px flex-1" />
    </div>
  )
}

interface SignInPageProps {
  /**
   * Where to go after signing in, when this page stands in for the one that was
   * opened. Without it, the `return_to` query parameter decides.
   */
  returnTo?: string
}

export function SignInPage({
  returnTo: openedPage,
}: Readonly<SignInPageProps>) {
  // providers === null means "still loading the enabled-providers list".
  const [providers, setProviders] = useState<AuthProvider[] | null>(null)
  // Password sign-in from the same discovery call (#1439); off until known.
  const [password, setPassword] = useState<ProvidersResponse['password']>({
    enabled: false,
    reset: 'admin',
  })
  const [providersError, setProvidersError] = useState<string>('')
  // signingIn holds the canonical name of the provider whose redirect is in
  // flight, so we can show a per-button spinner and disable the others.
  const [signingIn, setSigningIn] = useState<string | null>(null)
  // A password sign-in in flight holds the provider buttons.
  const [passwordBusy, setPasswordBusy] = useState(false)
  const [error, setError] = useState<string>('')
  // Whether the instance still has to be configured through /setup (#1239).
  const [setupRequired, setSetupRequired] = useState(false)

  const { login } = useAuth()
  const { displayName, hasCompanyBranding } = useSiteInfo()
  const { trackAuth } = useAnalytics()
  const [searchParams] = useSearchParams()
  // Where to send the user after login (e.g. back to an OAuth consent page).
  // Validated to a same-origin path; defaults to "/" when absent/unsafe.
  const returnTo = sanitizeReturnTo(openedPage ?? searchParams.get('return_to'))

  // Forget the address of a provider sign-in that was started and abandoned.
  // It would otherwise take over after a password or development sign-in here.
  useEffect(() => {
    consumeReturnTo()
  }, [])

  // Track signin page view when component mounts
  useEffect(() => {
    try {
      trackAuth({
        eventType: 'signin_page_view',
      })
    } catch (analyticsError) {
      console.error('Failed to track signin page view:', analyticsError)
    }
  }, [trackAuth])

  // Fetch the deployment's sign-in methods (providers, and whether password
  // sign-in is on) so the card reflects the actual configuration.
  useEffect(() => {
    let active = true
    authService
      .getSignInMethods()
      .then(fetched => {
        if (!active) return
        setPassword(fetched.password)
        setProviders(fetched.providers)
      })
      .catch((err: unknown) => {
        if (!active) return
        setProviders([])
        setProvidersError(
          err instanceof Error
            ? err.message
            : 'Failed to load sign-in options. Please try again.'
        )
      })
    return () => {
      active = false
    }
  }, [])

  // With no provider to sign in through, ask whether the instance is waiting
  // to be set up, so the page can say where the setup URL is. A failure here
  // only costs the hint.
  // "No way to sign in" means no provider AND no password sign-in: a
  // password-only instance is not waiting to be set up.
  const noProviders =
    providers?.length === 0 && providersError === '' && !password.enabled
  const hasProviders = (providers?.length ?? 0) > 0
  // The same rule DevLogin applies to show itself.
  const devLoginShown =
    environmentService.isDevLoginEnabled() &&
    (searchParams.get('dev_login') ?? 'true') === 'true'
  useEffect(() => {
    if (!noProviders) return
    let active = true
    setupService
      .getStatus()
      .then(status => {
        if (active) setSetupRequired(status.setup_required)
      })
      .catch((err: unknown) => {
        console.error('Failed to read the setup status:', err)
      })
    return () => {
      active = false
    }
  }, [noProviders])

  const handleSignIn = async (provider: AuthProvider) => {
    setError('')
    setSigningIn(provider.name)

    try {
      sessionStore.set(STORAGE_KEYS.LOGIN_METHOD, provider.display_name)
      // Persist across the IdP round-trip; honored when the user lands back.
      stashReturnTo(returnTo)
      await login(provider.name)
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : `Failed to sign in with ${provider.display_name}`
      )
      setSigningIn(null)
    }
  }

  return (
    <div className="bg-background text-foreground relative min-h-screen">
      <div className="grid min-h-screen lg:grid-cols-2">
        <PitchPanel />

        {/* Top-right theme toggle */}
        <div className="fixed top-4 right-4 z-20">
          <ThemeToggle />
        </div>

        <div className="relative grid place-items-center p-6 lg:p-8">
          {/* Light dot-grid backdrop on small screens (no pitch panel) */}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 opacity-60 lg:hidden dark:opacity-50"
            style={{
              backgroundImage:
                'radial-gradient(circle at 1px 1px, var(--border) 1px, transparent 0)',
              backgroundSize: '28px 28px',
              maskImage:
                'radial-gradient(ellipse at center, black 0%, transparent 70%)',
              WebkitMaskImage:
                'radial-gradient(ellipse at center, black 0%, transparent 70%)',
            }}
          />

          <div className="relative z-10 w-full max-w-sm">
            <div className="bg-card border-border rounded-lg border p-8">
              {/* A company's lockup leads the card at every size. VibeXP's own
                is here only on small screens: the pitch panel carries it on
                large ones. */}
              <div
                data-testid="sign-in-card-brand"
                className={hasCompanyBranding ? 'mb-5' : 'mb-5 lg:hidden'}
              >
                <Brand />
              </div>

              <h1 className="text-2xl font-bold tracking-tight">
                Sign in to {displayName}
              </h1>
              <p className="text-muted-foreground mt-1.5 text-sm">
                Your team&apos;s shared brain. Pick up where you left off.
              </p>

              {(error || providersError) && (
                <Alert variant="destructive" className="mt-5">
                  <AlertTitle>Sign in error</AlertTitle>
                  <AlertDescription>{error || providersError}</AlertDescription>
                </Alert>
              )}

              {password.enabled && providers !== null && (
                <div className="mt-6" data-testid="password-sign-in">
                  <PasswordSignInForm
                    returnTo={returnTo}
                    disabled={signingIn !== null}
                    onBusyChange={setPasswordBusy}
                    go={hardRedirect}
                  />
                </div>
              )}
              {password.enabled && hasProviders && <OrDivider />}

              <div
                className={cn(
                  'flex flex-col gap-2',
                  password.enabled && providers !== null ? '' : 'mt-6'
                )}
              >
                {providers === null && (
                  <Button disabled className="w-full">
                    <span className="border-primary-foreground/40 border-r-primary-foreground inline-block h-4 w-4 animate-spin rounded-full border-2" />
                    <span>Loading sign-in options…</span>
                  </Button>
                )}
                {noProviders && (
                  <p className="text-muted-foreground text-sm">
                    No login providers are configured for this deployment.
                  </p>
                )}
                {noProviders && setupRequired && (
                  <Alert data-testid="setup-required-hint">
                    <AlertTitle>
                      This instance is waiting to be set up
                    </AlertTitle>
                    <AlertDescription>
                      Look for the line starting with{' '}
                      <code className="font-mono">SETUP URL</code> in the server
                      logs and open that link to add a sign-in provider.
                    </AlertDescription>
                  </Alert>
                )}
                {providers?.map(provider => (
                  <Button
                    key={provider.name}
                    onClick={() => {
                      void handleSignIn(provider)
                    }}
                    disabled={signingIn !== null || passwordBusy}
                    className="w-full"
                  >
                    {signingIn === provider.name ? (
                      <>
                        <span className="border-primary-foreground/40 border-r-primary-foreground inline-block h-4 w-4 animate-spin rounded-full border-2" />
                        <span>Signing you in…</span>
                      </>
                    ) : (
                      <>
                        <ProviderIcon name={provider.name} />
                        <span>Continue with {provider.display_name}</span>
                      </>
                    )}
                  </Button>
                ))}
              </div>

              {/* Dev login is local only; the divider shows when it does. */}
              {devLoginShown && <OrDivider />}

              <DevLogin returnTo={returnTo} />

              <LegalLine />
            </div>

            {/* The pitch panel holds this row on large screens */}
            <SignInFooter
              className="mt-6 justify-center lg:hidden"
              showPoweredBy={hasCompanyBranding}
            />
          </div>
        </div>
      </div>
    </div>
  )
}
