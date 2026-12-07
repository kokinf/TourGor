package config

import "testing"

// Проверяет отклонение недопустимых данных
func TestProductionRejectsInsecureAuthentication(t *testing.T) {
	clearConfigEnv(t)
	for _, data := range []string{
		validConfig + "auth:\n  environment: production\n  local_http: true\n",
		validConfig + "auth:\n  environment: production\n  local_http: false\n  origin: http://example.test\n",
		validConfig + "auth:\n  environment: production\n  local_http: false\n  origin: https://example.test\n  bcrypt_cost: 4\n",
		validConfig + "auth:\n  origin: http://example.test\n",
		validConfig + "auth:\n  origin: http://localhost:8080/path\n",
	} {
		if _, err := Load(configFile(t, data)); err == nil {
			t.Fatal("insecure auth configuration accepted")
		}
	}
	if _, err := Load(configFile(t, validConfig+"auth:\n  environment: production\n  local_http: false\n  origin: https://example.test\n  bcrypt_cost: 12\n")); err != nil {
		t.Fatal(err)
	}
}
