# Agent Rules for evcc Project

This file provides guidance to AI coding agents when working with code in this repository.

## Project Overview

- evcc is an extensible EV Charge Controller and home energy management system written in Go with a Vue.js frontend
- The system manages electric vehicle charging, integrates with solar systems, and provides local energy management without cloud dependencies
- Architecture follows a plugin-based approach for device integrations

## Essential Commands

- `make` - build full application (UI + Go binary)
- `make build` - build Go binary only
- `make ui` - build UI assets only
- `make install` - install Go tools and dependencies
- `make install-ui` - install Node.js dependencies (`vp install`)
- `make test` - run Go tests
- `make test-ui` - run frontend tests
- `make lint` - run Go linting (golangci-lint)
- `make lint-ui` - run frontend linting
- `vp run dev` - start Vue dev server (http://127.0.0.1:7071)
- `vp run playwright` - run integration tests
- `build`, `openapi` and `test` are cached tasks in `vite.config.ts`, run through `vp run`
- `evcc --config [file] --disable-auth` - run a throw-away instance for UI checks without password setup
- `evcc --template-type [type] --template [file]` - test device templates
- `make docs` - generate template documentation

## Domain Knowledge

Deep documentation on specific subsystems is available in `docs/agents/`. Load what you need based on the task:

| File                                                          | When to load                                                                 |
| ------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| [Core Domain](docs/agents/core-domain.md)                     | Control loop, loadpoint logic, PV surplus, charge modes, tariffs, optimizer  |
| [Hardware Integrations](docs/agents/hardware-integrations.md) | Charger/meter/vehicle implementations, adding new devices                    |
| [Easee Architecture](docs/agents/easee-architecture.md)       | Easee charger (REST+SignalR, async correlation, concurrency)                 |
| [SMA EV Charger](docs/agents/sma-ev-charger.md)               | SMA EV Charger/eCharger (REST, SEMP, Modbus), shared codes, release/lock     |
| [OCPP Forwarder](docs/agents/ocpp-forwarder.md)               | OCPP proxy/forwarder (sidecar relay to upstream OCPP server, read-only mode) |
| [Tesla Fleet](docs/agents/tesla-fleet.md)                     | Tesla Fleet API onboarding, signing key, public paths, no-remote-access use  |
| [Battery Control](docs/agents/battery-control.md)             | Battery params (max/grid charge power, SoC), battery modes, `+set` help      |
| [Plugin System](docs/agents/plugin-system.md)                 | Plugin layer (HTTP, MQTT, Modbus, SunSpec, JS)                               |
| [Web UI & API](docs/agents/web-ui-api.md)                     | REST API, WebSocket, Vue frontend, authentication                            |
| [API Security](docs/agents/api-security.md)                   | Auth modes, JWT/API key/session, two-tier checks, credential storage         |
| [Security Model](docs/agents/security-model.md)               | Trust boundaries, plaintext secrets in evcc.db, file modes, backups, logs    |
| [Provider Auth](docs/agents/provider-auth.md)                 | Third-party logins (OAuth, device code, tokens), template `auth` block, UI   |
| [Chart Conventions](docs/agents/charts.md)                    | ECharts charts: axis units and scale rules, tooltips, layout                 |
| [Energy Analytics](docs/agents/energy-analytics.md)           | Energy page metrics: attribution, cost/CO2, forecast accuracy, missing data  |
| [Demand Predictor](docs/agents/demand-predictor.md)           | Heating demand forecast: strategies, physics model, temperature binning, kNN |
| [Discovery Hints](docs/agents/discovery-hints.md)             | Vendor registry update, adding and reviewing template `discovery` hints      |
| [Time and Time Zones](docs/agents/time.md)                    | Dates, times, day buckets, daylight saving, time zone in backend, UI, tests  |

### Loading guide by task type

- **Charger implementation** — hardware-integrations + core-domain
- **Easee charger work** — easee-architecture + core-domain
- **SMA EV Charger/eCharger work** — sma-ev-charger + hardware-integrations
- **Tesla vehicle work** — tesla-fleet + provider-auth
- **Meter implementation** — hardware-integrations + plugin-system
- **Battery meter or battery control** — battery-control + hardware-integrations + plugin-system
- **Vehicle implementation** — hardware-integrations
- **UI/frontend work** — web-ui-api
- **Chart work (ECharts, axes, tooltips)** — charts + web-ui-api
- **API endpoint work** — web-ui-api + core-domain
- **Auth / login / API key / permissions** — api-security + web-ui-api
- **Storing, exporting or logging a secret, encryption at rest** — security-model
- **Vehicle or device cloud login (OAuth, tokens, captcha)** — provider-auth + hardware-integrations
- **Config/template work** — plugin-system
- **Discovery hints / vendor registry update** — discovery-hints + plugin-system
- **Control loop / charging logic** — core-domain
- **Heating demand forecast / predictor strategies / temperature binning** — demand-predictor + core-domain
- **Energy page metrics (attribution, savings, accuracy)** — energy-analytics + charts
- **Anything that reads, builds, buckets or formats a date or time** — time
- **Bug in any area** — core-domain + relevant topic file(s)

## Architecture Guidelines

### Core Components

- **main.go** serves as entry point and embeds web assets and i18n files
- **cmd/** contains CLI commands, application setup, and various utility commands (configure, detect, migrate, etc.)
- **core/** contains core business logic with main files (loadpoint.go, site.go) and subdirectories:
  - **loadpoint/** - EV charging point management modules
  - **planner/** - Smart charging planning algorithms
  - **coordinator/** - Multi-loadpoint coordination logic
  - **session/** - Charging session management
  - **vehicle/** - Vehicle-specific core logic
  - **soc/** - State of charge handling
- **api/** contains API definitions and types
- **server/** handles HTTP server, WebSocket, MQTT, database operations, and various handlers
- **charger/**, **meter/**, **vehicle/** contain device integrations
- **tariff/** contains tariff integrations
- **plugin/** implements plugin system for device and tariff communication
- **assets/** contains Vue.js frontend application

### Frontend Structure

- **assets/js/** contains the main TypeScript/Vue.js application with:
  - **views/** - Vue page components (App.vue, Config.vue, Sessions.vue, etc.)
  - **components/** - Reusable Vue components
  - **composables/** - Vue utility functions
  - **types/** - TypeScript type definitions
  - **utils/** - Utility functions
  - **mixins/** - Vue mixins
- **assets/css/** contains application stylesheets
- **assets/public/** contains static assets and metadata
- **i18n/** contains internationalization files
- **tests/** contains Playwright integration tests and test configuration files
- **dist/** contains built frontend assets (generated)

## Writing Style

- No em dashes (—) in comments, commit messages, or docs. Use periods, commas, or colons
- Project name is `evcc`, always lowercase
- In user-facing strings, only mention `evcc` when needed to understand the context. Inside evcc's own UI the self-reference is usually redundant
- Acronyms uppercase in prose: OCPP, MQTT, HEMS, SoC
- Terminology: agreed terms per language with explanations live in `i18n/glossary/` (`en.json` + `<lang>.json`, rules in `README.md`). Check it before wording user-facing strings (including API descriptions in `assets/js/types/evcc.ts` and `server/openapi.yaml`), and extend it when a new concept gets a name
- Commit subjects: `Component: short description`, no trailing period. Sub-scope in parens: `Meter (Home Assistant): ...`. Use `chore:`/`fix:`/`docs:` only for non-feature changes

## Comment Style

- Prefer self-documenting code over comments; comment the _why_, not the _what_
- Default to no comment. Only add one for a non-obvious constraint, invariant, workaround, or surprising behavior. Keep it to one line, two if necessary
- Skip refs to the current task, PR, issue, or caller ("added for X flow", "see #1234"). Git history covers that
- Exception: Go exported identifiers follow godoc convention. Short `// FuncName does X` summary starting with the identifier name
- Exception: in device templates, name the register, and its unit if it has one, after a Modbus address (`address: 0xE02D # PV Power Estimate (W)`). Bare addresses are not self-documenting

## Go Coding Standards

### Core Principles

- Follow Go idioms and conventions (Effective Go)
- Use `gofmt` for formatting, self-documenting names, early returns
- Handle all errors explicitly with meaningful messages
- Use interfaces for behavior contracts (small, focused, single responsibility)
- Use `context.Context` for I/O, long-running, or cancelable operations
- Organize code into logical packages with clear responsibilities
- Prefer composition over inheritance, minimize external dependencies
- Avoid additional state. Before adding a struct field, flag or cache, check whether the value can be derived from state that already exists. Add state only when the functionality cannot work without it
- Navigate Go symbols with go-to-definition and find-references rather than text search; reserve text search for comments and string literals

### File Patterns

- `_blueprint.go` - templates for new device implementations
- `_enumer.go` - generated enum code
- `*_decorators.go` - generated decorator pattern implementations
- Validate interface implementations: `var _ Interface = (*Type)(nil)`
- Capabilities: register via `implement.Has`/`May` only when a capability is _conditional_ (runtime/config detection, e.g. `if cp.PhaseSwitching { implement.Has(...) }`). For capabilities present on every code path, declare a plain exported method plus `var _ api.Interface = (*Type)(nil)` instead. `api.Cap` resolves static methods via direct type assertion, so unconditional `implement.Has` is redundant. A type with no conditional capabilities needs neither the `implement.Caps` embed nor `implement.New()`

### Error Handling

- Wrap errors with context: `fmt.Errorf("context: %w", err)`
- Use `errors.As` and `errors.Is` for type checking
- Use `errors.Join` for combining errors (prefer custom `joinErrors` helper)
- Create domain-specific error types (ClassError, DeviceError)
- Use `backoff.Permanent(err)` for non-retryable errors
- Implement panic recovery with `defer` and `recover()` in script contexts

### Testing & Code Generation

- Use `testing` package with `testify/assert` and `testify/require`
- Table-driven tests with struct definitions for multiple cases
- Use `gomock` for interface mocking, `go:generate mockgen` for generation
- Reuse existing test helpers in the package (e.g. `meterlessLoadpoint`, `expectVehiclePublish` in `core`) before writing new setup or mocks
- Test both success and failure scenarios, use `require` for setup, `assert` for tests
- Use `go:generate` for code generation, regenerate after interface/enum changes
- Never manually edit generated files

### Context & Concurrency

- Use `context.Context` as first parameter for I/O operations
- Use `context.WithTimeout`, `context.WithCancel` appropriately
- Check `ctx.Done()` in long-running loops
- Propagate context through goroutines for proper cancellation
- Handle concurrent operations safely with Go's concurrency primitives

### Data Validation

- Filter `NaN` and `Infinity` values using `math.IsNaN()` and `math.IsInf()`
- Validate numeric inputs from external sources
- Use helper functions like `parseFloat()` that reject invalid values

## Vue.js/TypeScript Frontend Standards

### Core Architecture

- Use Vue 3 Options API (preferred over Composition API)
- Use reactive stores without Vuex/Pinia for cross-component state
- Use global app instance (`window.app`) only for: notifications (`raise()`), offline status (`setOffline()`/`setOnline()`), clearing notifications (`clear()`)
- Organize components by feature/domain in `assets/js/components/` subdirectories

### Component Development

- Use TypeScript for all new frontend code
- Use `const` instead of `function` for component methods (e.g., `const updateType = () =>`)
- Define TypeScript interfaces for component props, data, and API responses
- Implement accessibility features (tabindex, aria-label, keyboard handlers)
- Use descriptive names for variables, functions, and event handlers
- Use early returns for readability
- Prefer named computed properties over inline template expressions, even for single use. Readability beats saving lines
- Use configured Axios instance for HTTP communication

### State Management

- Never access the store from sub-components; keep them stateless and pass the values they need as props (emit events back to the parent). Only top-level views read from the store. This keeps components reusable and testable (e.g. Storybook should never mock the store).
- Use `reactive()` from Vue for simple global state
- Implement property setters for nested object updates using helper functions
- Use localStorage with reactive wrappers for persistent settings
- Use Vue `watch()` for automatic persistence of settings changes
- Separate concerns with dedicated stores (settings, application state)

### TypeScript Patterns

- Define comprehensive interfaces for API responses and application state
- Use enums for constants (e.g., `THEME`, `CURRENCY`)
- Extend global interfaces for window object augmentation
- Use union types for flexible but type-safe configurations
- Use generic types for reusable utility functions
- Handle type assertions carefully with proper error handling
- Create focused utility functions with proper TypeScript typing

### Styling & Internationalization

- Use CSS Custom Properties for theming (semantic names: `--evcc-green`, `--evcc-battery`)
- No inline `style` attributes; use Bootstrap utility classes or scoped CSS (inline only for truly dynamic values)
- Use the custom media queries from `assets/css/breakpoints.css` (`@media (--sm-and-up)`) for responsive breakpoints, never raw px `min-width`/`max-width`. Write mobile-first and override upwards instead of adding max-width queries
- Use `$t()` function for all user-facing strings
- Update both `i18n/en.json` and `i18n/de.json` for new strings
- Use hierarchical namespace: `{section}.{component}.{purpose}`
- Examples: `config.vehicle.titleAdd`, `main.vehicleStatus.charging`
- Action patterns: `titleAdd`, `titleEdit`, `save`, `cancel`, `delete`, `validateSave`
- Use placeholders for dynamic content: `{soc}`, `{duration}`, `{value}`
- Prefer context-specific keys over generic ones
- Test with German translations (20-40% longer text)
- Keep separators and trailing punctuation (`: `, `…`, `—`) in the template, not in the translation value.

### Testing

- Write integration tests using Playwright for user workflows
- Use Storybook for component development and visual testing
- Use semantic selectors (roles, labels, button text); `data-testid` only when necessary
- Test error states and loading states

## Playwright Integration Testing

### Test Organization

- **Location**: `tests/` directory with `.spec.ts` files
- **Configuration**: `.evcc.yaml` files for different test scenarios
- **Utilities**: `tests/utils.ts` for common helpers, `tests/evcc.ts` for binary management
- **Categories**: `config-*.spec.ts` (UI config), `sessions.spec.ts`/`plan.spec.ts` (workflows), `smart-cost.spec.ts`/`limits.spec.ts` (features), `backup-restore.spec.ts`/`auth.spec.ts` (integration)

### Test Configuration

- Base URL: `http://127.0.0.1:7070`
- Parallel execution with different ports per worker for isolation
- Uses `./evcc` binary with test-specific configuration files
- Each worker uses isolated temporary database files
- Always runs with English UI language

### Essential Commands

- Must build before testing executing playwright `make ui build` since it uses the binary. For manual testing assets are build and reloaded automatically (vite dev).
- Run tests: `vp run playwright` or `vpx playwright test`
- Debug: `vpx playwright test --debug`
- Specific test: `vpx playwright test tests/config-loadpoint.spec.ts`

### Selector Strategy

- **Preferred**: Semantic selectors using `getByRole()`, `getByLabel()`, `getByText()`
- **Fallback**: `data-testid` only when semantic selectors aren't available
- **Examples**:
  - `page.getByRole("button", { name: "Add charger" })`
  - `page.getByLabel("Manufacturer").selectOption("Demo charger")`
  - `page.getByRole("listitem", { name: "Draggable: First Loadpoint" })` (using aria-label)
  - `page.getByTestId("loadpoint")` (fallback only)
- never use `.locator()` or `class` and `id`-based selectors

### Test Patterns

- Use test-specific `.evcc.yaml` configurations
- Import utilities from `tests/utils.ts` for common operations
- Focus on complete user journeys rather than isolated interactions
- Use `expectModalVisible()` and `expectModalHidden()` helpers
- Test configuration persistence across application restarts
- Standard structure: import `{ start, stop, baseUrl }` from `./evcc`, use `test.afterEach(stop)`
- Never use fixed timeouts. Wait on element state (visibility, count, value) instead.
- Never use `page.waitForLoadState("networkidle")`. SPAs keep emitting requests (websockets, polling), so it either races or hangs. Wait for the specific element / value you need instead.
- Keep test names and describe titles short and concrete. They should complement each other, not repeat. Prefer `describe("aux meter") test("create")` over `describe("aux meter") test("create aux meter and verify it appears")`. Drop scenario filler like "and lands in section", "appears correctly", "ensure".

## Device Integration & Configuration

### Plugin System

- Device types: chargers, meters, vehicles, tariffs
- Plugin protocols: Modbus, HTTP, MQTT, JavaScript, Go
- Define device capabilities and configuration in templates at `templates/definition/[type]/`
- Don't restate param properties that `util/templates/defaults.yaml` already defines for that param name. Properties (description, help, type, unit, default, example, required, advanced, mask, private, usages, …) are inherited from defaults; only specify a property in a template to give it a _different_ value. Restating the same value is redundant duplication: reference the param by `name` alone. To add to the inherited `description` or `help` instead of replacing it, start the text with `...` in each language (`en: ... Valid range 50-3000`).
- To share a different set of values between templates, define an override with a name suffix in `defaults.yaml` (e.g. `maxchargepower+set`, only the differing properties) and reference it by that name in `params`. In `render` and in user configuration the param keeps its base name (`maxchargepower`).
- Test templates: `evcc --template-type [type] --template [file]`
- Template docs are generated by CI into the gitignored `templates/docs`; `make docs` only previews them locally, there is nothing to commit
- When implementing or debugging against a third-party device library (eebus-go/ship/spine-go, ocpp-go, modbus/SunSpec), consult the library's current upstream documentation before coding rather than relying on recalled API details

### Configuration

- Use YAML format for all configuration files (default: `evcc.yaml`, or specify with `--config`)
- Provide clear validation and error messages for invalid configurations
- Support template-based device configurations with meaningful defaults
- Use SQLite as default database (default: `evcc.db`, or specify with `--database`) with proper migrations and data integrity

## Security & Performance Guidelines

### Security

- Validate all user inputs and sanitize data before database storage
- Use secure protocols (TLS) for external integrations
- Implement proper authentication and authorization
- Never log sensitive information (passwords, tokens, personal data)

### Performance

- Optimize database queries with appropriate indexes
- Handle concurrent operations safely with Go's concurrency primitives
- Implement proper caching strategies and connection pooling
- Avoid blocking operations in main application loop

## Issues and Log Files

When you report a bug or add findings to an issue, always post the full log, not only your analysis of it. Maintainers need the raw log to verify the analysis.

- Post the complete, contiguous log from evcc startup until after the problem, with level `trace` for the affected device. Excerpts, tables and summaries may accompany the log but never replace it.
- Post it with the issue, do not just offer to provide it later. If it is too long for the issue text, attach it as a file. If you cannot attach files, ask the user to do it before you submit the issue.
- Remove passwords, tokens and personal data. Replace only these values and keep all lines.
- If no full log exists, say so explicitly. Mark conclusions the log does not prove as assumptions.

## Pull Request Descriptions

Structure PR descriptions in this order. No headlines. Be concise.

1. **References first line**: link related issues or PRs (`fixes #1123`, `replaces #222`, `pairs with org/repo#345`). PRs should almost always reference an issue or related PR — only skip in rare exceptions (e.g. trivial typo fixes).
2. **Intro**: one or a few concise sentences framing what the PR does and why it was created this way. The full problem description belongs in the linked issue, not here.
3. **Bullet list**: most significant changes or user-facing implications. Lead with the most significant.
4. **TODO section** (only if open points remain):

   ```
   **TODO**
   - [ ] item a
   - [ ] item b
   ```

Avoid file paths, line numbers, or code listings reproduced from the diff. Include a code snippet only when it conveys the contract (event shape, API signature) more clearly than prose. No testing section, test plan, checklist or test results, no co-author footers.

Never state that `go build`, `go vet`, `go test -race`, or `gofmt` pass (or any "all checks/tests green" phrasing). These are non-negotiable givens that must already be fulfilled, not noteworthy results.

## Pull Request CI and Reviews

- After opening or updating a pull request, watch CI until every check has finished. Work is not done while checks are still running. Fix failures on the same branch and keep watching until the run is green.
- Keep `.github/CODEOWNERS` in sync when a pull request adds, renames, deletes or changes device templates, following the rules in its header. Add the pull request author as owner in the same pull request unless the header excludes them, and flag a missing update when reviewing.
- Do not argue with automated review bots such as Sourcery. Either implement the suggestion or resolve the thread. No rebuttal comments.

## AI Attribution

Work produced by an AI agent must be attributable as such on GitHub. Append the tool's attribution footer to every PR description, issue body, review, and comment written by an agent, for example:

```
🤖 Generated with [Claude Code](https://claude.com/claude-code)
```

Commit messages are the exception: no footer, and no `Co-Authored-By` trailer. Never dress agent work up as human review (e.g. "PR by an agent but looks good to me") in place of the footer.
