import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import process from "node:process";
import { expect, test } from "vitest";

const verifyScript = new URL("../../../../scripts/af-verify.sh", import.meta.url);

const npmStub = String.raw`#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$AF_VERIFY_TEST_LOG"
case "$1" in
  ci)
    mkdir -p node_modules
    cp package-lock.json node_modules/.package-lock.json
    if node -e 'const p = require("./package.json"); process.exit(p.dependencies?.vitest || p.devDependencies?.vitest ? 0 : 1)'; then
      mkdir -p node_modules/vitest
    fi
    ;;
  test) exit "$AF_VERIFY_TEST_EXIT_CODE" ;;
esac
`;

const npxStub = String.raw`#!/usr/bin/env bash
printf '%s\n' "$*" >> "$AF_VERIFY_TEST_LOG"
`;

interface FixtureOptions {
  testScript?: boolean;
  vitestDependency?: "dependencies" | "devDependencies";
  installedVitest?: boolean;
  staleLockfile?: boolean;
  changedSource?: boolean;
  testExitCode?: number;
}

function runWebVerification({
  testScript = true,
  vitestDependency,
  installedVitest = false,
  staleLockfile = false,
  changedSource = false,
  testExitCode = 0,
}: FixtureOptions) {
  const repo = mkdtempSync(join(tmpdir(), "af-verify-web-"));
  try {
    const webui = join(repo, "webui");
    const nodeModules = join(webui, "node_modules");
    const bin = join(repo, "bin");
    const log = join(repo, "commands.log");
    const git = (...args: string[]) => execFileSync("git", args, { cwd: repo });

    git("init", "-q", "-b", "master");
    mkdirSync(join(repo, "scripts"));
    mkdirSync(webui);
    copyFileSync(verifyScript, join(repo, "scripts", "af-verify.sh"));
    const manifest = {
      ...(testScript ? { scripts: { test: "vitest run" } } : {}),
      ...(vitestDependency ? { [vitestDependency]: { vitest: "3.2.7" } } : {}),
    };
    writeFileSync(join(webui, "package.json"), JSON.stringify(manifest));
    const lockfile = join(webui, "package-lock.json");
    writeFileSync(lockfile, JSON.stringify({ lockfileVersion: 3, packages: { "": manifest } }));
    git("add", "scripts/af-verify.sh", "webui/package.json", "webui/package-lock.json");
    git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false",
      "-c", "core.hooksPath=/dev/null", "commit", "-qm", "Create verification fixture");

    if (changedSource) {
      mkdirSync(join(webui, "src"));
      writeFileSync(join(webui, "src", "fixture.ts"), "export {};\n");
      git("add", "webui/src/fixture.ts");
    }

    mkdirSync(nodeModules);
    if (installedVitest) mkdirSync(join(nodeModules, "vitest"));
    const installedLockfile = join(nodeModules, ".package-lock.json");
    copyFileSync(lockfile, installedLockfile);
    const older = new Date("2025-01-01T00:00:00Z");
    const newer = new Date("2025-01-02T00:00:00Z");
    utimesSync(lockfile, older, staleLockfile ? newer : older);
    utimesSync(installedLockfile, older, staleLockfile ? older : newer);

    mkdirSync(bin);
    writeFileSync(join(bin, "npm"), npmStub, { mode: 0o755 });
    writeFileSync(join(bin, "npx"), npxStub, { mode: 0o755 });
    writeFileSync(log, "");
    const result = spawnSync("bash", ["scripts/af-verify.sh", "web"], {
      cwd: repo,
      encoding: "utf8",
      env: {
        ...process.env,
        PATH: `${bin}${delimiter}${process.env.PATH ?? ""}`,
        AF_VERIFY_BASE: "master",
        AF_VERIFY_TEST_LOG: log,
        AF_VERIFY_TEST_EXIT_CODE: String(testExitCode),
      },
    });
    if (result.error) throw result.error;
    return { ...result, commands: readFileSync(log, "utf8").trimEnd().split("\n") };
  } finally {
    rmSync(repo, { recursive: true, force: true });
  }
}

const install = "ci --no-audit --no-fund";

test("runs configured tests before building with a fresh install", () => {
  const result = runWebVerification({ vitestDependency: "devDependencies", installedVitest: true });
  expect(result.status, result.stderr).toBe(0);
  expect(result.commands).toEqual(["test", "run build"]);
});

test("builds without testing or reinstalling when the manifest has no tests or Vitest", () => {
  const result = runWebVerification({ testScript: false });
  expect(result.status, result.stderr).toBe(0);
  expect(result.commands).toEqual(["run build"]);
});

test("reinstalls a fresh install that is missing declared Vitest", () => {
  const result = runWebVerification({ vitestDependency: "dependencies" });
  expect(result.status, result.stderr).toBe(0);
  expect(result.commands).toEqual([install, "test", "run build"]);
});

test("reinstalls when the installed lockfile is older than the project lockfile", () => {
  const result = runWebVerification({ testScript: false, staleLockfile: true });
  expect(result.status, result.stderr).toBe(0);
  expect(result.commands).toEqual([install, "run build"]);
});

test("runs tests after lint and stops before the build when they fail", () => {
  const result = runWebVerification({
    vitestDependency: "devDependencies",
    installedVitest: true,
    changedSource: true,
    testExitCode: 7,
  });
  expect(result.status, result.stderr).toBe(7);
  expect(result.commands).toEqual(["eslint src/fixture.ts", "test"]);
});
