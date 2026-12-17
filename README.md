# JadiSah Application

Repository kode aplikasi **JadiSah** (Backend Go + Frontend Next.js) dan pipeline CI GitOps.

Infrastruktur Kubernetes, Ansible playbooks, ArgoCD, dan Monitoring (Grafana LGTM) dikelola di repository terpisah:
- Infra & GitOps Repo: [`k8s-platform-infra`](https://github.com/khensin166/k8s-platform-infra)

## Structure
- `frontend/`: Next.js web application.
- `backend/`: Go (Gin) REST API.
- `docs/`: Project documentation and Database ERD.
- `.github/workflows/`: CI pipelines (lint, test, build & push ke GHCR, lalu bump image tag ke `k8s-platform-infra`).

## Getting Started

### 1. Database (Local Dev)
Run PostgreSQL via Docker:
```bash
docker compose up -d
```

### 2. Backend
Run the Go API (runs on port 8080):
```bash
cd backend
go run ./cmd/server
```

### 3. Frontend
Run the Next.js development server (runs on port 3000):
```bash
cd frontend
npm run dev
```

## CI/CD Strategy (GitOps)
- Push ke `staging` / `develop` (`backend/**` atau `frontend/**`): Lint, Test, Build & Push image ke GHCR (`<short-sha>` & `staging`), lalu bump image tag di `k8s-platform-infra/apps/jadisah/staging/`. ArgoCD akan auto-sync ke cluster.
- Push ke `main` (`backend/**` atau `frontend/**`): Re-tag image `staging` → `prod-<short-sha>`, `production`, `latest`, lalu bump image tag di `k8s-platform-infra/apps/jadisah/production/`. ArgoCD menunggu approval manual sync.
- **Required GitHub Secret**: `INFRA_REPO_TOKEN` (Fine-grained PAT dengan izin `Contents: Read and write` pada repo `k8s-platform-infra`).
