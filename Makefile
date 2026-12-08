PLUGIN ?= voyage-embeddings

.PHONY: build test package

build test package:
	$(MAKE) -C "$(PLUGIN)" $@
