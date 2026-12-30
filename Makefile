.PHONY: verify policy
verify:
	python3 scripts/gate.py
policy:
	python3 scripts/policy.py
