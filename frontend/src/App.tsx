import { HelmetProvider } from 'react-helmet-async'
import { BrowserRouter as Router, Route, Routes } from 'react-router'

import { AlertContainer } from '@/components/AlertContainer'
import { AuthGate } from '@/components/auth/AuthGate'
import { ReturnToResumeAfterAuth } from '@/components/auth/ReturnToResumeAfterAuth'
import { SignInPage } from '@/components/auth/SignInPage'
import { ErrorBoundary } from '@/components/ErrorBoundary'
import { InvitationAcceptHandshake } from '@/components/invitations/InvitationAcceptHandshake'
import { InvitationResumeAfterAuth } from '@/components/invitations/InvitationResumeAfterAuth'
import { Layout } from '@/components/layout/Layout'
import { Root } from '@/components/layout/Root'
import { Toaster } from '@/components/ui/sonner'
import { AlertProvider } from '@/contexts/AlertContext'
import { AuthProvider } from '@/contexts/AuthContext'
import { OrganizationProvider } from '@/contexts/OrganizationContext'
import { RequireOrganization } from '@/features/no-organization/RequireOrganization'
import { GETTING_STARTED_PATH } from '@/features/onboarding/autoOpen'
import { OnboardingApp } from '@/features/onboarding/OnboardingApp'
import { OnboardingRedirect } from '@/features/onboarding/OnboardingRedirect'
import { OrganizationLinkSwitch } from '@/features/organization-scope/OrganizationLinkSwitch'
import { OrganizationScope } from '@/features/organization-scope/OrganizationScope'
import { SiteInfoProvider } from '@/features/site-info/SiteInfoProvider'
import { SiteInfoTitle } from '@/features/site-info/SiteInfoTitle'
import { usePageTracking } from '@/hooks'
import { ThemeProvider } from '@/lib/theme'
import { AdminRoutes } from '@/pages/admin/AdminRoutes'
import { AdminShell } from '@/pages/admin/AdminShell'
import { RequireInstanceAdmin } from '@/pages/admin/RequireInstanceAdmin'
import { AcceptInvitation } from '@/pages/auth/AcceptInvitation'
import { AccountResetPage } from '@/pages/auth/AccountResetPage'
import { AccountSetupPage } from '@/pages/auth/AccountSetupPage'
import { AuthCallback } from '@/pages/auth/AuthCallback'
import { ForgotPasswordPage } from '@/pages/auth/ForgotPasswordPage'
import { OAuthConsentPage } from '@/pages/auth/OAuthConsentPage'
import { SharedPrompt } from '@/pages/prompts/SharedPrompt'
import { SetupPage } from '@/pages/setup/SetupPage'
import { AppRoutes } from '@/routes'

function PageTracker() {
  usePageTracking()
  return null
}

function BareLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <Root>
      {children}
      <Toaster />
    </Root>
  )
}

function MainApp() {
  return (
    <Root>
      <AuthGate>
        {/* Before the resume components, so it sees a pending invitation or
            return_to before they consume it, and stands aside. */}
        <OnboardingRedirect />
        <ReturnToResumeAfterAuth />
        <InvitationResumeAfterAuth />
        {/* After the resume components, so an invitation link in flight is
            still handled; before TeamProvider, so a user with no
            organization makes no team request (#1748). */}
        <OrganizationLinkSwitch>
          <RequireOrganization>
            <OrganizationScope>
              <InvitationAcceptHandshake />
              <Layout>
                <AppRoutes />
              </Layout>
            </OrganizationScope>
          </RequireOrganization>
        </OrganizationLinkSwitch>
      </AuthGate>
      <Toaster />
    </Root>
  )
}

/**
 * The instance-admin portal (epic #450).
 *
 * A sibling of `MainApp`, not a route inside it: everything under `/admin` is
 * instance-scoped, so it deliberately mounts **no** `TeamProvider` or
 * `ProjectProvider` and not the team-scoped `Layout`. Only `Root` + `AuthGate`
 * are shared, then `RequireInstanceAdmin` fails closed for everyone else.
 */
function AdminApp() {
  return (
    <Root>
      <AuthGate>
        <RequireInstanceAdmin>
          <AdminShell>
            <AdminRoutes />
          </AdminShell>
        </RequireInstanceAdmin>
      </AuthGate>
      <Toaster />
    </Root>
  )
}

function App() {
  return (
    <ErrorBoundary>
      <HelmetProvider>
        <AuthProvider>
          <SiteInfoProvider>
            <SiteInfoTitle />
            <AlertProvider>
              <ThemeProvider defaultTheme="system">
                <Router>
                  <PageTracker />
                  <OrganizationProvider>
                    <Routes>
                      <Route
                        path="/login"
                        element={
                          <BareLayout>
                            <SignInPage />
                          </BareLayout>
                        }
                      />
                      <Route
                        path="/auth/callback"
                        element={
                          <BareLayout>
                            <AuthCallback />
                          </BareLayout>
                        }
                      />
                      <Route
                        path="/invitations/accept/:token"
                        element={
                          <BareLayout>
                            <AcceptInvitation />
                          </BareLayout>
                        }
                      />
                      <Route
                        path="/oauth/consent"
                        element={
                          <BareLayout>
                            <OAuthConsentPage />
                          </BareLayout>
                        }
                      />
                      <Route
                        path="/shared/prompts/:token"
                        element={
                          <BareLayout>
                            <SharedPrompt />
                          </BareLayout>
                        }
                      />
                      {/* An admin-created account's first password (#1440). The
                      token is in the URL fragment; the page strips it. */}
                      <Route
                        path="/account/setup"
                        element={
                          <BareLayout>
                            <AccountSetupPage />
                          </BareLayout>
                        }
                      />
                      {/* A reset link (#1439), emailed or handed over by an
                      administrator; the token is in the URL fragment. */}
                      <Route
                        path="/account/reset"
                        element={
                          <BareLayout>
                            <AccountResetPage />
                          </BareLayout>
                        }
                      />
                      <Route
                        path="/forgot-password"
                        element={
                          <BareLayout>
                            <ForgotPasswordPage />
                          </BareLayout>
                        }
                      />
                      {/* First-run setup (#1239): outside the auth gate, since a
                      setup session has no user. */}
                      <Route
                        path="/setup"
                        element={
                          <BareLayout>
                            <SetupPage />
                          </BareLayout>
                        }
                      />
                      {/* Must precede the catch-all, which would otherwise swallow
                      /admin into the team-scoped MainApp shell. */}
                      <Route path="/admin/*" element={<AdminApp />} />
                      <Route
                        path={GETTING_STARTED_PATH}
                        element={<OnboardingApp />}
                      />
                      <Route path="/*" element={<MainApp />} />
                    </Routes>
                  </OrganizationProvider>
                  <AlertContainer />
                </Router>
              </ThemeProvider>
            </AlertProvider>
          </SiteInfoProvider>
        </AuthProvider>
      </HelmetProvider>
    </ErrorBoundary>
  )
}

export default App
