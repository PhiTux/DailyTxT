#!/bin/sh
set -e

# Ensure data directory exists
mkdir -p "${DATA_PATH:-/data}"

# Remove unencrypted temp files of uploads that were interrupted by a crash or shutdown
rm -f "${TMPDIR:-/tmp}"/multipart-*

# Run backend in background
/usr/local/bin/dailytxt &
BACKEND_PID=$!

echo "Started backend (PID $BACKEND_PID)"

# The files are edited below. Always start from the original ones, because the
# changes would be applied twice when the container is restarted.
HTML_DIR=/usr/share/nginx/html
ORIG_DIR=/usr/share/nginx/html-orig
if [ ! -f "$ORIG_DIR/.complete" ]; then
    mkdir -p "$ORIG_DIR"
    cp "$HTML_DIR/index.html" "$HTML_DIR/manifest.webmanifest" "$ORIG_DIR/"
    touch "$ORIG_DIR/.complete"
fi
cp "$ORIG_DIR/index.html" "$ORIG_DIR/manifest.webmanifest" "$HTML_DIR/"

# Edit some files to make dailytxt work on a subpath provided by BASE_PATH 
if [ -n "${BASE_PATH:-}" ]; then
    # remove leading and trailing slash if exists
    BASE_PATH="${BASE_PATH#/}"
    BASE_PATH="${BASE_PATH%/}"
    # print the BASE_PATH being used
    echo "Using BASE_PATH: '$BASE_PATH'"

    # Update base href in app.html
    sed -i "s|href=\"/|href=\"|g" /usr/share/nginx/html/index.html
    
    # Update base path in app.html
    sed -i "s|base: \"|base: \"/$BASE_PATH|g" /usr/share/nginx/html/index.html

    # Update import-paths in app.html
    sed -i "s|import(\"|import(\"/$BASE_PATH|g" /usr/share/nginx/html/index.html

    # Update manifest.webmanifest base
    sed -i "s|start_url\":\"/|start_url\":\"/$BASE_PATH|g" /usr/share/nginx/html/manifest.webmanifest
    sed -i "s|src\":\"|src\":\"/$BASE_PATH|g" /usr/share/nginx/html/manifest.webmanifest
fi

# export PUBLIC_DEMO_MODE variable for frontend usage
sed -i "s|\'%PUBLIC_DEMO_MODE%\'|$PUBLIC_DEMO_MODE|g" /usr/share/nginx/html/index.html

nginx -g 'daemon off;' &
NGINX_PID=$!

# Forward the stop-signal, so that both processes can shut down gracefully
STOPPING=""
stop() {
    STOPPING=1
    kill -QUIT "$NGINX_PID" 2>/dev/null || true
    kill -TERM "$BACKEND_PID" 2>/dev/null || true
}
trap stop TERM INT QUIT

# Wait until one of the two processes exits. Without the backend (e.g. killed because of too little
# memory) nginx would only answer with "502 Bad Gateway", so stop the whole container then
# and let Docker restart it. ("wait -n" does not work reliably in busybox.)
while [ -z "$STOPPING" ] && kill -0 "$BACKEND_PID" 2>/dev/null && kill -0 "$NGINX_PID" 2>/dev/null; do
    sleep 2 &
    wait $! || true # is interrupted immediately by a stop-signal
done

if [ -n "$STOPPING" ]; then
    wait "$NGINX_PID" "$BACKEND_PID" || true
    exit 0
fi

echo "Backend or nginx exited unexpectedly. Stopping container..."
trap - TERM INT QUIT
# Do not wait for open connections here, so that the restart is not delayed
kill -KILL "$NGINX_PID" "$BACKEND_PID" 2>/dev/null || true
exit 1
