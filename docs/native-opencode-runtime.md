# Official OpenCode native steering

OpenCode 2.4.1 exposes an authenticated V2 session API with native synthetic
messages and `steer` inbox delivery. WebMux's production OpenCode steering
adapter is not implemented or qualified yet; this document records the native
capability control for issue #1094. V1 routes must not be substituted for V2.

Run the control with an unmodified official binary:

```sh
python3 scripts/qualify-opencode-steering.py --binary /path/to/opencode \
  --evidence /private/path/to/new-receipt.json
```

The control creates an isolated home, configuration, server password, and
loopback-only model endpoint. It supplies no inherited provider credentials,
uses a synthetic model response, and terminates its fixture server afterward.
It does not connect to a user's OpenCode service or session. The receipt file
must not already exist.

The macOS arm64 control passed against official OpenCode 2.4.1:

- Missing HTTP authentication is refused.
- A non-resuming synthetic message enters the named native inbox without a
  model call. Reading the inbox returns that exact item.
- Repeating the same native ID returns the original receipt. Reusing that ID
  in another session or for another message kind returns HTTP 409.
- After consumption, reading the exact native message ID returns the synthetic
  advice text. Retrying that ID after the session becomes idle preserves its
  identity and content, leaves the inbox empty, and does not start another model
  request. The reconstructed receipt timestamp differs from its enqueue time;
  consumers must compare identity/content rather than whole receipt bytes.
- Restarting the disposable official server preserves the consumed native
  message and leaves the completed session idle, with no extra model request.
- While the initial native model request is held, a steering message can be
  admitted to the original session. Releasing the response produces a second
  native model request containing the steering text. The initial request does
  not contain that text.

This proves native inbox and model-consumption behavior. It does not prove
WebMux authorization/fencing, receipt recovery after restart, TUI rendering,
default launcher integration, evaluator integration, or production enrollment.
Those remain acceptance work in #1094. A queued item by itself must never be
reported as model-consumed advice or useful task progress.

References: [V2 API](https://opencode.ai/docs/build/api),
[model configuration](https://opencode.ai/docs/models/), and
[V1 migration/authentication](https://opencode.ai/docs/migrate-v1/).
