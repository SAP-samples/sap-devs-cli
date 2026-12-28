package cfcli

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCFEnv_VCAPServicesDefaultRedactsCredentialsAndScrubsURIs(t *testing.T) {
	raw := `Getting env variables for app bookshop-srv in org my-org / space dev as user@example.com...

System-Provided:
{
  "VCAP_SERVICES": {
    "hana": [
      {
        "label": "hana",
        "name": "bookshop-db",
        "plan": "hdi-shared",
        "tags": ["hana", "database"],
        "credentials": {
          "host": "zeus.hana.prod.eu-central-1.whitney.dbaas.ondemand.com",
          "port": "443",
          "schema": "BOOKSHOP_HDI",
          "vendor": "SAP",
          "hdi_user": "BOOKSHOP_DT",
          "hdi_password": "HdiSuperSecret}Password!",
          "password": "RuntimeSecretPassword",
          "certificate": "-----BEGIN CERTIFICATE-----\nMIIB...",
          "key": "-----BEGIN PRIVATE KEY-----\nMIIE...",
          "uri": "postgres://dbadmin:P@ssw0rd123@pg.internal:5432/bookshop",
          "url": "jdbc:sap://zeus.hana:443/?encrypt=true&password=JdbcSecret99",
          "custom_vendor_pin": "987654",
          "uaa": {
            "url": "https://my-sub.authentication.eu10.hana.ondemand.com",
            "xsappname": "bookshop!t999",
            "clientid": "sb-bookshop",
            "clientsecret": "UaaClientSecretValue",
            "verificationkey": "-----BEGIN PUBLIC KEY-----"
          },
          "endpoints": {
            "api": "https://svc-user:svc-pass@api.internal.sap/v1",
            "signing_key": "TopSecretEndpointKey"
          }
        }
      }
    ]
  }
}

User-Provided:
{
  "environment_json": {
    "NODE_ENV": "production",
    "AWS_SECRET_ACCESS_KEY": "aws-secret-val",
    "EXTERNAL_APIKEY": "ext-api-key-val",
    "DB_PWD": "db-pwd-val",
    "JWT_PRIVATE_PEM": "pem-val",
    "OAUTH_CLIENT": "oauth-val",
    "TLS_CA_CERT": "cert-val",
    "SAS_TOKEN": "sas-val",
    "SERVICE_CRED": "cred-val",
    "REDIS_URL": "rediss://:redisSecret789@redis.internal:6379/0"
  }
}

Running Environment Variable Groups:
{
  "running_env_json": {
    "UPSTREAM_URI": "https://tok_live_abc@upstream.example.com/hook",
    "RUNNER_PASSCODE": "runner-pass"
  }
}

Staging Environment Variable Groups:
{
  "staging_env_json": {
    "NPM_AUTH_HEADER": "Bearer npm_secret",
    "SAFE_STAGE_FLAG": "enabled"
  }
}
`

	env := parseCFEnv(raw)
	serializedBytes, err := json.Marshal(env)
	require.NoError(t, err)
	serialized := string(serializedBytes)

	// No secret substrings may appear anywhere in the serialized output
	for _, secret := range []string{
		"HdiSuperSecret}Password!",
		"RuntimeSecretPassword",
		"BOOKSHOP_DT",
		"BEGIN CERTIFICATE",
		"BEGIN PRIVATE KEY",
		"P@ssw0rd123",
		"dbadmin",
		"JdbcSecret99",
		"987654",
		"sb-bookshop",
		"UaaClientSecretValue",
		"BEGIN PUBLIC KEY",
		"svc-user:svc-pass",
		"TopSecretEndpointKey",
		"aws-secret-val",
		"ext-api-key-val",
		"db-pwd-val",
		"pem-val",
		"oauth-val",
		"cert-val",
		"sas-val",
		"cred-val",
		"redisSecret789",
		"tok_live_abc",
		"runner-pass",
		"npm_secret",
	} {
		assert.NotContains(t, serialized, secret, "secret %q must be redacted", secret)
	}

	// Safe non-secret metadata must remain intact
	sys := env.SystemProvided.(map[string]any)
	vcap := sys["VCAP_SERVICES"].(map[string]any)
	hana := vcap["hana"].([]any)[0].(map[string]any)
	creds := hana["credentials"].(map[string]any)

	assert.Equal(t, "zeus.hana.prod.eu-central-1.whitney.dbaas.ondemand.com", creds["host"])
	assert.Equal(t, "443", creds["port"])
	assert.Equal(t, "BOOKSHOP_HDI", creds["schema"])
	assert.Equal(t, "SAP", creds["vendor"])
	assert.Equal(t, "[REDACTED]", creds["hdi_password"])
	assert.Equal(t, "[REDACTED]", creds["custom_vendor_pin"])
	assert.Equal(t, "postgres://[REDACTED]@pg.internal:5432/bookshop", creds["uri"])
	assert.Equal(t, "jdbc:sap://zeus.hana:443/?encrypt=true&password=[REDACTED]", creds["url"])

	uaa := creds["uaa"].(map[string]any)
	assert.Equal(t, "https://my-sub.authentication.eu10.hana.ondemand.com", uaa["url"])
	assert.Equal(t, "bookshop!t999", uaa["xsappname"])
	assert.Equal(t, "[REDACTED]", uaa["clientsecret"])

	eps := creds["endpoints"].(map[string]any)
	assert.Equal(t, "https://[REDACTED]@api.internal.sap/v1", eps["api"])
	assert.Equal(t, "[REDACTED]", eps["signing_key"])

	userEnv := env.UserProvided.(map[string]any)["environment_json"].(map[string]any)
	assert.Equal(t, "production", userEnv["NODE_ENV"])
	assert.Equal(t, "rediss://[REDACTED]@redis.internal:6379/0", userEnv["REDIS_URL"])
	assert.Equal(t, "[REDACTED]", userEnv["AWS_SECRET_ACCESS_KEY"])

	stageEnv := env.Staging.(map[string]any)["staging_env_json"].(map[string]any)
	assert.Equal(t, "enabled", stageEnv["SAFE_STAGE_FLAG"])
	assert.Equal(t, "[REDACTED]", stageEnv["NPM_AUTH_HEADER"])
}
