# SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
# SPDX-License-Identifier: MIT
# Periscope build & deploy
IMAGE ?= periscope:0.1.0
REGISTRY ?=                # e.g. registry.example.com/team — empty = local
CHART := deploy/chart/periscope
K3D_CLUSTER ?= periscope-dev
RELEASE ?= periscope
NAMESPACE ?= periscope
VALUES ?=

IMAGE_TAG := $(lastword $(subst :, ,$(IMAGE)))

ifeq ($(REGISTRY),)
 IMAGE_FULL := $(IMAGE)
else
 IMAGE_FULL := $(REGISTRY)/$(IMAGE)
endif

.PHONY: build-image push-image import-k3d deploy undeploy redeploy lint chart-lint

build-image:
	docker build -t $(IMAGE_FULL) .

push-image:
ifndef REGISTRY
	$(error REGISTRY empty — local images only; skip push or set REGISTRY)
endif
	docker push $(IMAGE_FULL)

import-k3d:
	k3d image import $(IMAGE_FULL) -c $(K3D_CLUSTER)

chart-lint:
	helm lint $(CHART)

deploy:
	@# deploy the image built here, not the chart's published default; VALUES can still override it
	printf 'image: {repository: "%s", tag: "%s"}\n' '$(patsubst %:$(IMAGE_TAG),%,$(IMAGE_FULL))' '$(IMAGE_TAG)' | \
	  helm upgrade --install $(RELEASE) $(CHART) -n $(NAMESPACE) --create-namespace -f - $(VALUES)

redeploy: build-image import-k3d deploy
	kubectl -n $(NAMESPACE) rollout restart deploy/$(RELEASE)-periscope

undeploy:
	helm uninstall $(RELEASE) -n $(NAMESPACE)
