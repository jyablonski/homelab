# Tilt dev loop for app-owned workloads. Targets `apps/*` releases only.
#
# The dev loop, by file type:
#   - App source (apps/<app>/src, api jobs/): live-synced into the running pod;
#     uvicorn --reload (api/runner via values-dev.yaml), Django runserver
#     autoreload, and process restarts for Dagster/Go pick changes up in-place.
#   - Dependency/build inputs (pyproject.toml, uv.lock, go.mod, go.sum,
#     Dockerfile, entrypoint.sh): full image rebuild + redeploy. These are the
#     build-context files not covered by a sync() step, so Tilt rebuilds
#     automatically; ignore= keeps tests/values/secrets/.venv out of that set.
#   - Helm inputs (helmfile.yaml, charts/workload/**, values*.yaml,
#     secrets.sops.yaml): watched below, re-render via helmfile and redeploy.
#   - Django migrations stay manual: the entrypoint only migrates an
#     uninitialized DB; run `make migrate` to apply new migrations.

load("ext://restart_process", "custom_build_with_restart", "docker_build_with_restart")

allow_k8s_contexts("default")

APP_NAMES = ["django", "api", "mcp", "runner", "workload-chart-example", "agenda", "tools"]

def app_image_ref(name):
    return "registry.home:5000/homelab/%s" % name

# --- Helm rendering ---------------------------------------------------------
# `local()` does not track which files helmfile reads, so watch them
# explicitly; any change re-runs the Tiltfile, which re-renders the releases.
watch_file("helmfile.yaml")
for f in listdir("charts/workload", recursive=True):
    watch_file(f)
for name in APP_NAMES:
    for dep in ["values.yaml", "values-dev.yaml.gotmpl", "secrets.sops.yaml"]:
        path = "apps/%s/%s" % (name, dep)
        if os.path.exists(path):
            watch_file(path)
watch_file("apps/runner/rbac.yaml")
# Dagster splits its values across role-specific files rather than one values.yaml.
for dep in [
    "values-common.yaml",
    "values-code-server.yaml",
    "values-webserver.yaml",
    "values-daemon.yaml",
    "secrets.sops.yaml",
]:
    watch_file("apps/dagster/%s" % dep)

# One render for all app releases. `-e dev` activates the per-app
# values-dev.yaml.gotmpl overlays (uvicorn --reload, single replica Go app).
k8s_yaml(local("helmfile -e dev -l bootstrap=app template", quiet=True))

# make up/sync apply this via a helmfile presync hook, but hooks don't run
# under `helmfile template`, so apply it directly here.
k8s_yaml("apps/runner/rbac.yaml")


# --- Python apps -------------------------------------------------------------
# Files in apps/<app>/ that are not image build inputs (Dockerfiles COPY
# explicitly, so there is no .dockerignore); keep them out of Tilt's context
# watch so editing them never triggers an image rebuild.
PYTHON_NON_IMAGE_FILES = [
    "tests",
    ".venv",
    "htmlcov",
    ".pytest_cache",
    ".coverage",
    "**/__pycache__",
    "*.pyc",
    "values.yaml",
    "values-dev.yaml.gotmpl",
    "secrets.sops.yaml",
    "README.md",
]

def python_app(
    name,
    sync_dirs,
    links=[],
    objects=[],
    port_forwards=[],
    extra_ignores=[],
):
    app_dir = "apps/%s" % name
    docker_build(
        app_image_ref(name),
        app_dir,
        dockerfile="%s/Dockerfile" % app_dir,
        live_update=[sync("%s/%s" % (app_dir, d), "/app/%s" % d) for d in sync_dirs],
        ignore=PYTHON_NON_IMAGE_FILES + extra_ignores,
    )
    k8s_resource(
        name,
        links=links,
        objects=objects,
        port_forwards=port_forwards,
    )


python_app(
    "django",
    sync_dirs=["src"],
    extra_ignores=["src/staticfiles"],
    links=[
        link("http://django.home/admin", "Django admin"),
        link("http://django.home/healthz", "Health"),
    ],
)

python_app(
    "api",
    sync_dirs=["src", "jobs"],
    links=[
        link("http://api.home/docs", "API docs"),
        link("http://api.home/healthz", "Health"),
        link("http://api.home/metrics", "Metrics"),
    ],
)

python_app(
    "mcp",
    sync_dirs=["src"],
    port_forwards=[8000],
    links=[
        link("http://localhost:8000/mcp", "MCP (via port-forward)"),
        link("http://localhost:8000/healthz", "Health (via port-forward)"),
    ],
)

python_app(
    "runner",
    sync_dirs=["src"],
    links=[
        link("http://runner.home", "Runner"),
        link("http://runner.home/healthz", "Health"),
    ],
    objects=["runner:role", "runner:rolebinding"],
    extra_ignores=["rbac.yaml"],
)


# --- Node app ----------------------------------------------------------------
# Files in apps/<app>/ that are not image build inputs; keep them out of Tilt's
# context watch so editing them never triggers an image rebuild (no
# .dockerignore, so the Dockerfile's COPY steps are the only source of truth).
NODE_NON_IMAGE_FILES = [
    "node_modules",
    ".next",
    "**/*.test.ts",
    "**/*.test.tsx",
    "values.yaml",
    "values-dev.yaml.gotmpl",
    "secrets.sops.yaml",
    "README.md",
]

def node_app(name, sync_dirs, links=[]):
    app_dir = "apps/%s" % name
    docker_build(
        app_image_ref(name),
        app_dir,
        dockerfile="%s/Dockerfile" % app_dir,
        live_update=[sync("%s/%s" % (app_dir, d), "/app/%s" % d) for d in sync_dirs],
        ignore=NODE_NON_IMAGE_FILES,
    )
    k8s_resource(name, links=links)

# server.ts and src/server/ are loaded once by the custom Node server, so live
# sync does not reload them; edits there need a pod restart (or image rebuild).
node_app(
    "agenda",
    sync_dirs=["src"],
    links=[
        link("http://agenda.home", "Agenda"),
        link("http://agenda.home/healthz", "Health"),
    ],
)


# --- Dagster -----------------------------------------------------------------
# Three deployments (code server, webserver, daemon) share one image. Build it
# once; Tilt live-syncs src into every pod using it and restarts each role's
# process so Dagster reloads already-imported Python modules.
#
# docker_build cannot pass named build contexts, so build through
# scripts/service-image.sh, which adds apps/dbt as the `dbt` context. dbt
# changes are not live-synced: the baked manifest would go stale, so they
# trigger a full rebuild instead.
custom_build_with_restart(
    app_image_ref("dagster"),
    'IMAGE_REF="$EXPECTED_REF" scripts/service-image.sh build dagster',
    # Only the dbt inputs the Dockerfile copies, so dbt-only tooling files
    # (pyproject.toml, uv.lock, fixtures) never trigger a rebuild.
    deps=["apps/dagster"] + [
        "apps/dbt/%s" % f
        for f in [
            "dbt_project.yml",
            "profiles.yml",
            "packages.yml",
            "package-lock.yml",
            "macros",
            "models",
        ]
    ],
    entrypoint=["/app/entrypoint.sh"],
    live_update=[sync("apps/dagster/src", "/app/src")],
    ignore=PYTHON_NON_IMAGE_FILES + [
        "values-common.yaml",
        "values-code-server.yaml",
        "values-webserver.yaml",
        "values-daemon.yaml",
    ],
)
k8s_resource("dagster-code-server")
k8s_resource(
    "dagster-webserver",
    links=[link("http://dagster.home", "Dagster UI")],
    resource_deps=["dagster-code-server"],
)
k8s_resource("dagster-daemon", resource_deps=["dagster-code-server"])


# --- Go app ------------------------------------------------------------------
# The runtime image only contains a compiled binary, so syncing source files
# would do nothing. Instead: cross-compile locally on source/module changes,
# sync the binary, and restart the process in-place (restart_process wrapper).
local_resource(
    "workload-chart-example-compile",
    "cd apps/workload-chart-example && CGO_ENABLED=0 GOOS=linux GOARCH=amd64" +
    " go build -o build/workload-chart-example ./src/main.go",
    deps=[
        "apps/workload-chart-example/src",
        "apps/workload-chart-example/go.mod",
        "apps/workload-chart-example/go.sum",
    ],
)

docker_build_with_restart(
    app_image_ref("workload-chart-example"),
    "apps/workload-chart-example",
    dockerfile="apps/workload-chart-example/Dockerfile.tilt",
    entrypoint=["/app/workload-chart-example"],
    only=["build"],
    live_update=[
        sync(
            "apps/workload-chart-example/build/workload-chart-example",
            "/app/workload-chart-example",
        ),
    ],
)

k8s_resource(
    "workload-chart-example",
    resource_deps=["workload-chart-example-compile"],
    links=[
        link("http://workload-chart.home/health/ready", "Health"),
        link("http://workload-chart.home/metrics", "Metrics"),
    ],
)


# --- Tools (jobs-only Go app) ------------------------------------------------
# No long-running pod to live-update: source changes rebuild the image so the
# next scheduled or Runner-triggered backup Job uses it.
docker_build(
    app_image_ref("tools"),
    "apps/tools",
    dockerfile="apps/tools/Dockerfile",
    only=["Dockerfile", "go.mod", "go.sum", "cmd", "pkg"],
)
k8s_resource("tools-postgres-backup", new_name="tools")
