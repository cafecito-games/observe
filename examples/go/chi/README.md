# Chi v5 + Observe Go SDK Example

This isolated Go module demonstrates using `github.com/cafecito-games/observe/sdk/go/observehttp`
with a real [`github.com/go-chi/chi/v5`](https://pkg.go.dev/github.com/go-chi/chi/v5) router while
keeping Chi out of `sdk/go/go.mod`.

## What it covers

- `router.Use(observehttp.Middleware(...))` registered inside the Chi router before handlers
- `RouteNamer` reading `chi.RouteContext(request.Context()).RoutePattern()` after dispatch,
  returning `""` on absent context or empty pattern so unmatched routes fall back to the HTTP method
  and never expose `URL.Path` or query strings
- Nested `router.Mount` route templates (`/api/v1/accounts/{id}`)
- `Skip` for `/healthz`
- `middleware.Recoverer` registered after `observehttp.Middleware` so recovered panics record HTTP
  `500` (`internal_error`) with the matched route template
- Child span creation from `request.Context()` inside handlers

## Running tests

Against the pinned released `sdk/go` version:

```sh
GOWORK=off go test -race -count=1 ./...
```

Against the local `sdk/go` checkout (from the repository root, without `replace` directives):

```sh
workspace=$(mktemp -d)
trap 'rm -rf "$workspace"' EXIT
repo=$PWD
(cd "$workspace" && go work init "$repo/sdk/go" "$repo/examples/go/chi")
(cd "$repo/examples/go/chi" && GOWORK="$workspace/go.work" go test -race -count=1 ./...)
```
