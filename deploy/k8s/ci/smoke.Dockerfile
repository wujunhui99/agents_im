# Minimal image used by the CI smoke pipeline. It is built by Kaniko inside a
# Kubernetes backend step and pushed to the in-cluster Zot registry.
#
# Base image comes from the DaoCloud Docker Hub mirror because this node cannot
# reach registry-1.docker.io directly; the mirror is reachable over HTTPS.
FROM docker.m.daocloud.io/library/busybox:stable-musl

ARG CI_COMMIT_SHA=local
RUN echo "agents-im ci-smoke ${CI_COMMIT_SHA}" > /ci-smoke.txt

CMD ["cat", "/ci-smoke.txt"]
