# SPDX-License-Identifier: GPL-3.0-only
# e2e test image: Playwright browsers plus the test dependencies installed from
# the committed package-lock.json at build time. Tests run with --network none.
ARG PLAYWRIGHT_IMAGE=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
FROM ${PLAYWRIGHT_IMAGE}
WORKDIR /e2e
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund && chmod -R a+rX /e2e
ENV NODE_PATH=/e2e/node_modules PATH=/e2e/node_modules/.bin:$PATH
CMD ["bash", "/src/test/e2e/run.sh"]
