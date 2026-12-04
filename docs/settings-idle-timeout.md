# Idle session timeout

In **Settings**, leave **Idle session timeout (minutes)** blank for Never, or enter a whole number of minutes from 1 to 10080 (seven days). The server persists the choice in `app.yaml`:

```yaml
app:
  ui:
    idle_timeout_minutes: 30
```

Zero means Never and is the default for existing installations. Saving applies the new duration to the current browser immediately; other already-open browsers pick it up when they reload their configuration. Settings changes retain the existing administrator checks.

The timer signs an inactive authenticated browser out. Keyboard, pointer, touch and wheel interaction count as activity, including activity in another same-owner tab on this browser origin. Terminal output, server polling and automated recovery do not extend it. Returning to a suspended page checks elapsed time before accepting new activity.

Idle sign-out closes the browser view without stopping its server-side terminal or agent tasks. Running work and recovery checkpoints remain available after signing in again. Never disables this browser idle timer; the existing eight-hour login-token expiry and account/password revocation still apply. This is a browser convenience control, not a server-enforced credential idle-revocation policy. With authentication disabled there is no sign-in session to expire.

The unpublished `3a9b2380` implementation used `session_timeout.idle_minutes`. Integration uses the canonical `ui.idle_timeout_minutes` setting shipped by #938/#940; its hook, configuration, settings and browser acceptance cases are retained against this interface. No deployed configuration is migrated by this source change.
