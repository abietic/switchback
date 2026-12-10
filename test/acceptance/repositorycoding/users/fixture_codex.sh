#!/bin/sh
# Route native OAuth refreshes to the test issuer in the isolated network.
export CODEX_REFRESH_TOKEN_URL_OVERRIDE=http://users-model:8081/oauth/token
exec /opt/switchback/node_modules/.bin/codex-original "$@"
