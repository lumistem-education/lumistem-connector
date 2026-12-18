#!/usr/bin/env bash
set -euo pipefail

version="${1:?Usage: build-release.sh TAG OS ARCH [OUTPUT_DIR]}"
target_os="${2:?Missing OS}"
target_arch="${3:?Missing architecture}"
output_dir="${4:-dist}"

if [[ ! "$version" =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]]; then
    echo "Tag must contain only letters, numbers, dots, underscores and hyphens." >&2
    exit 1
fi

case "$target_os/$target_arch" in
    windows/amd64|darwin/amd64|darwin/arm64|linux/amd64|linux/arm64) ;;
    *) echo "Unsupported target: $target_os/$target_arch" >&2; exit 1 ;;
esac

service_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
mkdir -p "$output_dir"
output_dir="$(cd "$output_dir" && pwd)"

package_name="lumistem-compiler-${version}-${target_os}-${target_arch}"
package_dir="$(mktemp -d)"
trap 'rm -rf "$package_dir"' EXIT

binary_name="lumistem-compiler"
ldflags="-s -w"
if [[ "$target_os" == windows ]]; then
    binary_name+=".exe"
    ldflags+=" -H=windowsgui"
fi

cd "$service_dir"
CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" go build \
    -trimpath -buildvcs=false -ldflags="$ldflags" \
    -o "$package_dir/$binary_name" ./cmd/server

if [[ "$target_os" == windows ]]; then
    (cd "$package_dir" && zip -q "$output_dir/$package_name.zip" "$binary_name")
elif [[ "$target_os" == darwin ]]; then
    app_name="LumiSTEM Compiler.app"
    app_dir="$package_dir/$app_name"
    bundle_version="${version#v}"
    bundle_build="${bundle_version%%[-+]*}"
    mkdir -p "$app_dir/Contents/MacOS" "$app_dir/Contents/Resources"
    mv "$package_dir/$binary_name" "$app_dir/Contents/MacOS/$binary_name"
    cat > "$app_dir/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleDevelopmentRegion</key>
    <string>en</string>
    <key>CFBundleDisplayName</key>
    <string>LumiSTEM Compiler</string>
    <key>CFBundleExecutable</key>
    <string>${binary_name}</string>
    <key>CFBundleIdentifier</key>
    <string>org.lumistem.compiler</string>
    <key>CFBundleInfoDictionaryVersion</key>
    <string>6.0</string>
    <key>CFBundleName</key>
    <string>LumiSTEM Compiler</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleShortVersionString</key>
    <string>${bundle_version}</string>
    <key>CFBundleVersion</key>
    <string>${bundle_build}</string>
    <key>LSUIElement</key>
    <true/>
    <key>NSHighResolutionCapable</key>
    <true/>
</dict>
</plist>
PLIST
    tar -czf "$output_dir/$package_name.tar.gz" -C "$package_dir" "$app_name"
else
    tar -czf "$output_dir/$package_name.tar.gz" -C "$package_dir" "$binary_name"
fi
