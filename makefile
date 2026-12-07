.PHONY: image android-image test

image:
	docker build --pull --build-arg AGENT_UID=$$(id -u) --build-arg AGENT_GID=$$(id -g) -t agent-sandbox:latest .

android-image: image
	docker build --build-arg AGENT_UID=$$(id -u) --build-arg AGENT_GID=$$(id -g) --build-arg HOST_SDK_DIR=$$HOME/Android/Sdk -f Dockerfile.android -t agent-sandbox-android:latest .

test:
	tests/mounts.sh
	openshell sandbox create --name isolation-test --from agent-sandbox:latest --policy policies/claude.yaml --no-auto-providers --detach -- sleep infinity
	openshell sandbox exec --name isolation-test -- bash -c "$$(cat tests/inside.sh)"; rc=$$?; openshell sandbox delete isolation-test; exit $$rc
