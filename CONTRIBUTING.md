# Contributing

## Setup

Follow [Getting started](README.md#getting-started). To work on the backend outside Docker:

```bash
docker compose up -d db mqtt
cd backend
go run ./cmd/api          # and, in other terminals, ./cmd/simulator and ./cmd/edge
```

## Before you push

CI runs all of this:

```bash
cd backend && gofmt -l . && go vet ./... && go test ./...
cd app && dart format lib test && flutter analyze && flutter test
bash scripts/smoke.sh     # when you changed anything about messages, deployment or failure handling
```

## Conventions

- **Run it before calling it done.** If something could not be run (hardware, another system), say so in the code and the docs.
- **Break your fix to check its test.** A test that stays green proves nothing.
- **Database changes** are a new file in `backend/migrations/`. Never edit one that has been released.
- **Safety limits** in `backend/internal/edge/safety.go` are only loosened with a reason in the pull request.
- **Comments say why**, not what.
- Text in the app is plain language for people who don't know the technology.
