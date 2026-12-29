##---------- Preliminaries ----------------------------------------------------
.POSIX:     # Get reliable POSIX behaviour
.SUFFIXES:  # Clear built-in inference rules

##---------- Variables --------------------------------------------------------
KO_DOCKER_REPO = ko.local/spectrum
PUBLISH_REPO = cr.asic.li/applications/spectrum

##---------- Build targets ----------------------------------------------------

help: ## Show this help message (default)
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

run: ## Run application with live reload
	air

prod: ## Run application
	go run . --serve

build: ## Build the binary
	go build -o spectrum .

.PHONY: test
test: ## Test
	go clean -testcache
	go test ./...

save: ## Save websites: make save URLS="https://a.com https://b.com"
	go run . --save $(URLS)

gc: ## Remove stored files no site uses any more
	go run . --gc

image: ## Build the container image with ko
	KO_DOCKER_REPO=$(KO_DOCKER_REPO) ko build --bare --tags latest .

publish: ## Build and push the image to cr.asic.li, tagged with the latest git tag and latest
	KO_DOCKER_REPO=$(PUBLISH_REPO) ko build --bare --tags $$(git describe --tags --abbrev=0),latest .

serve: ## Run the container image locally
	docker run --rm -p 8080:8080 -v $$(pwd)/data:/data --user 1000:1000 -e HOME=/tmp -e DATA_DIR=/data \
		-e CHROME_PATH=/headless-shell/headless-shell -e CHROME_NO_SANDBOX=true $(KO_DOCKER_REPO):latest --serve

compose: image ## Run docker compose stack
	docker compose up -d

logs: ## Follow the container logs
	docker compose logs -f
