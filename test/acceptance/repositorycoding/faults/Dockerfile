ARG WORKER_IMAGE
FROM ${WORKER_IMAGE}
USER 0:0
RUN mv /opt/switchback/node_modules/.bin/codex /opt/switchback/node_modules/.bin/codex-original
COPY --chmod=0555 offline_codex.py /opt/switchback/node_modules/.bin/codex
