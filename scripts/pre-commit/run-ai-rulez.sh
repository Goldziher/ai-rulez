#!/usr/bin/env bash

# run-ai-rulez.sh ensures an ai-rulez binary is available without requiring Go,
# downloads a released binary if needed, and then executes it with the provided arguments.
#
# AI_RULEZ_RESOLVE_ONLY=1 skips execution: it prints the resolved binary's path on stdout and
# exits 0 once the binary is available, so a caller (the setup-ai-rulez Action) can add its
# directory to PATH instead of running a single command through this script.
# AI_RULEZ_USE_PATH=0 bypasses PATH discovery so setup actions honor the requested release.

set -euo pipefail

AI_RULEZ_VERSION="${AI_RULEZ_VERSION:-v5.19.0}"
AI_RULEZ_BINARY="${AI_RULEZ_BINARY:-}"
AI_RULEZ_CACHE_DIR="${AI_RULEZ_CACHE_DIR:-$HOME/.cache/ai-rulez/pre-commit}"
AI_RULEZ_RESOLVE_ONLY="${AI_RULEZ_RESOLVE_ONLY:-0}"
AI_RULEZ_USE_PATH="${AI_RULEZ_USE_PATH:-1}"

if [[ -n "$AI_RULEZ_BINARY" ]]; then
  # An explicit binary that cannot run is an error, not a reason to run a different one.
  if [[ ! -f "$AI_RULEZ_BINARY" || ! -x "$AI_RULEZ_BINARY" ]]; then
    echo "AI_RULEZ_BINARY is not executable: $AI_RULEZ_BINARY" >&2
    exit 1
  fi
  BINARY_PATH="$AI_RULEZ_BINARY"
elif [[ "$AI_RULEZ_USE_PATH" == "1" ]] && command -v ai-rulez >/dev/null 2>&1; then
  BINARY_PATH="$(command -v ai-rulez)"
else
  TAG="${AI_RULEZ_VERSION}"
  VERSION="${TAG#v}"

  uname_s="$(uname -s)"
  case "$uname_s" in
  Linux*) PLATFORM="linux" ;;
  Darwin*) PLATFORM="darwin" ;;
  MINGW* | MSYS* | CYGWIN* | Windows_NT) PLATFORM="windows" ;;
  *)
    echo "Unsupported platform: $uname_s" >&2
    exit 1
    ;;
  esac

  uname_m="$(uname -m)"
  case "$uname_m" in
  x86_64 | amd64) ARCH="amd64" ;;
  arm64 | aarch64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $uname_m" >&2
    exit 1
    ;;
  esac

  if [[ "$PLATFORM" == "darwin" && "$ARCH" == "amd64" ]]; then
    echo "Intel macOS (x86_64) is not supported; ai-rulez ships Apple Silicon (arm64) builds only" >&2
    exit 1
  fi

  ext="tar.gz"
  if [[ "$PLATFORM" == "windows" ]]; then
    ext="zip"
  fi

  archive_name="ai-rulez_${VERSION}_${PLATFORM}_${ARCH}.${ext}"
  download_url="https://github.com/Goldziher/ai-rulez/releases/download/${TAG}/${archive_name}"
  checksum_url="https://github.com/Goldziher/ai-rulez/releases/download/${TAG}/checksums.txt"

  cache_dir="${AI_RULEZ_CACHE_DIR}/${TAG}/${PLATFORM}-${ARCH}"
  mkdir -p "$cache_dir"

  exe_suffix=""
  if [[ "$PLATFORM" == "windows" ]]; then
    exe_suffix=".exe"
  fi

  BINARY_PATH="${cache_dir}/ai-rulez${exe_suffix}"

  if [[ ! -x "$BINARY_PATH" ]]; then
    tmp_dir="$(mktemp -d)"
    cleanup() {
      rm -rf "$tmp_dir"
    }
    trap cleanup EXIT

    archive_path="${tmp_dir}/${archive_name}"
    echo "Downloading ai-rulez ${TAG} for ${PLATFORM}/${ARCH}..." >&2
    curl -fsSL "$download_url" -o "$archive_path"

    # Fail closed, like the npm and PyPI wrappers: no checksum, no install.
    if ! curl -fsSL "$checksum_url" -o "${tmp_dir}/checksums.txt" 2>/dev/null; then
      echo "Could not download checksums.txt, refusing to install an unverified binary" >&2
      exit 1
    fi
    expected_sum="$(awk -v name="$archive_name" '$2 == name || $2 == "*" name { print $1; exit }' "${tmp_dir}/checksums.txt")"
    if [[ -z "$expected_sum" ]]; then
      echo "No checksum for ${archive_name} in checksums.txt, refusing to install an unverified binary" >&2
      exit 1
    fi
    if command -v shasum >/dev/null 2>&1; then
      actual_sum="$(shasum -a 256 "$archive_path" | awk '{print $1}')"
    elif command -v sha256sum >/dev/null 2>&1; then
      actual_sum="$(sha256sum "$archive_path" | awk '{print $1}')"
    else
      echo "Neither shasum nor sha256sum is available, refusing to install an unverified binary" >&2
      exit 1
    fi
    if [[ "$expected_sum" != "$actual_sum" ]]; then
      echo "Checksum verification failed for ${archive_name}" >&2
      exit 1
    fi

    if [[ "$ext" == "zip" ]]; then
      if command -v unzip >/dev/null 2>&1; then
        unzip -q "$archive_path" -d "$tmp_dir"
      elif tar --version 2>/dev/null | grep -q bsdtar; then
        tar -xf "$archive_path" -C "$tmp_dir"
      elif command -v powershell.exe >/dev/null 2>&1 && command -v cygpath >/dev/null 2>&1; then
        AI_RULEZ_ZIP="$(cygpath -w "$archive_path")" AI_RULEZ_DEST="$(cygpath -w "$tmp_dir")" \
          powershell.exe -NoProfile -NonInteractive -Command \
          'Expand-Archive -LiteralPath $env:AI_RULEZ_ZIP -DestinationPath $env:AI_RULEZ_DEST -Force'
      else
        echo "unzip is required to extract ai-rulez" >&2
        exit 1
      fi
    else
      tar -xzf "$archive_path" -C "$tmp_dir"
    fi

    if [[ "$PLATFORM" == "windows" && -f "${tmp_dir}/liter_llm_ffi.dll" ]]; then
      mv "${tmp_dir}/liter_llm_ffi.dll" "$cache_dir/liter_llm_ffi.dll"
    fi
    mv "${tmp_dir}/ai-rulez${exe_suffix}" "$BINARY_PATH"
    chmod +x "$BINARY_PATH"
    trap - EXIT
    cleanup
  fi
fi

if [[ "$AI_RULEZ_RESOLVE_ONLY" == "1" ]]; then
  printf '%s\n' "$BINARY_PATH"
  exit 0
fi

exec "$BINARY_PATH" "$@"
