COMPOSE ?= docker compose
COMPOSE_ENC ?= docker compose -f docker-compose.yml -f docker-compose.encrypted.yml
TEMPORAL ?= $(COMPOSE) exec temporal temporal --disable-config-file --address 127.0.0.1:7233

.PHONY: demo demo-encrypted test reset workflows logs down

demo: ## Build images and start the full stack
	$(COMPOSE) up --build --detach
	@echo "Release Operations UI: http://localhost:8080"
	@echo "Temporal UI:           http://localhost:8233"

demo-encrypted: ## Generate a fresh ML-KEM-768 key and start the encrypted stack with Codec Server
	@mkdir -p .run
	@docker run --rm alpine:3.21 sh -c "head -c 64 /dev/urandom | od -An -tx1 | tr -d ' \n'" > .run/mlkem768.seed
	@chmod 600 .run/mlkem768.seed
	$(COMPOSE) down --volumes
	$(COMPOSE_ENC) up --build --detach
	@echo "Release Operations UI: http://localhost:8080"
	@echo "Temporal UI:           http://localhost:8233 (Codec Server: http://localhost:8080/codec)"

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
