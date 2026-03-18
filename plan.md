1. **Create `pkg/rpc/handler_test.go`:** I will create a test file in the `pkg/rpc` directory.
2. **Add test for invalid JSON:** I will add a test `TestHandle_InvalidJSON` that initializes a new `Handler` and calls `Handle` with an invalid JSON byte slice. It will assert that the returned error JSON structure matches the JSON-RPC error response for parse errors (`code: -32700`).
3. **Run pre-commit steps:** Complete pre commit steps to ensure proper testing, verifications, reviews and reflections are done.
4. **Submit change:** Once everything works and tests pass, I will submit the change.
