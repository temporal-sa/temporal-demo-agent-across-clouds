COMPOSE ?= docker compose
TEMPORAL ?= $(COMPOSE) exec temporal temporal --disable-config-file --address 127.0.0.1:7233

.PHONY: demo test reset workflows logs down

demo: ## Build images and start the full stack
	$(COMPOSE) up --build --detach
	@echo "Release Operations UI: http://localhost:8080"
	@echo "Temporal UI:           http://localhost:8233"

test: ## Run Go tests with -race inside a container
	$(COMPOSE) run --rm --build test

reset: ## Tear down local state and restart cleanly
	$(COMPOSE) down --volumes
	$(COMPOSE) up --detach

workflows: ## List running Workflows on the local Temporal server
	$(TEMPORAL) workflow list --query 'ExecutionStatus="Running"'

logs: ## Follow container logs
	$(COMPOSE) logs --follow

down: ## Stop and remove local containers and volumes
	$(COMPOSE) down --volumes
