package permission

import "testing"

// SEC-002: "Allow always" everywhere writes the command as it stands into rules.yaml, so
// one that carries a password or a token is not made a rule there. Found on 2026-12-09 in
// a real rules.yaml: two sqlpackage commands with a database's connection string, its
// password included.
func TestCarriesCredential(t *testing.T) {
	for _, cmd := range []string{
		`sqlpackage /Action:Extract /TargetFile:x.dacpac '/SourceConnectionString:Data Source=db.example.net;User ID=admin;Password=Qx&Ort:Po4?;Encrypt=True'`,
		`PGPASSWORD=hunter2 psql -h db -U me`,
		`mysql -u root --password=hunter2 app`,
		`mysql -u root --password hunter2 app`,
		`gpg --batch --passphrase "correct horse" -d f.gpg`,
		`curl -H "Authorization: Bearer abcdef123456" https://api.example.com`,
		`curl -H 'Authorization: Basic dXNlcjpwYXNz' https://api.example.com`,
		`curl -H "X-Api-Key:abc123" https://api.example.com`,
		`curl -H "X-Api-Key: abc123" https://api.example.com`,
		`curl --header 'X-Auth-Token: abc123' https://api.example.com`,
		`curl -H 'Cookie: session=abc123' https://example.com`,
		`http GET example.com 'Private-Token: abc123'`,
		`curl https://me:hunter2@example.com/x`,
		`curl "https://api.example.com/x?access_token=abc123&page=2"`,
		`curl -d '{"user": "me", "password": "hunter2"}' https://example.com/login`,
		`export GITHUB_TOKEN=whatever`,
		`echo ghp_0123456789abcdefghijABCDEFGHIJ012345`,
		`aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE`,
		`openssl rsa -in k.pem -passin pass:hunter2`,
		`az storage blob list --account-name a --account-key abc123== -c c`,
		`npm config set //registry.npmjs.org/:_authToken=abc123`,
		`terraform apply -var "db_password=hunter2"`,
		`kubectl create secret generic s --from-literal=password=hunter2`,
		"psql \\\n  \"postgres://me:hunter2@db/app\"",
	} {
		if !CarriesCredential(cmd) {
			t.Errorf("no credential seen in %q", cmd)
		}
	}
	for _, cmd := range []string{
		`git status`,
		`git commit --author="A B <a@b.example>" -m "fix the build"`,
		`git clone git@github.com:org/repo.git`,
		`grep -rn "password=" src/`,
		`grep -rn 'token:' .`,
		`mysql -u root --password=$DB_PASS app`,
		`mysql -u root --password "$DB_PASS" app`,
		`PGPASSWORD="$PGPASSWORD" psql`,
		`curl -H "Authorization: Bearer $TOKEN" https://api.example.com`,
		`curl -H "Authorization: Bearer ${TOKEN}" https://api.example.com`,
		`curl -H "X-Api-Key: $API_KEY" https://api.example.com`,
		`curl -H "Accept: application/json" -H "Content-Type: application/json" -H "Cache-Control: no-cache" https://api.example.com`,
		`grep -rn "token: " docs/`,
		`grep -n 'password:' config.yaml`,
		`docker login -u me --password-stdin`,
		`docker run -u 1000:1000 img`,
		`gpg --passphrase-file pass.txt -d f.gpg`,
		`kubectl get secret my-secret -o yaml`,
		`kubectl create token my-sa`,
		`gh auth token`,
		`gh secret set NAME --body-file f`,
		`PWD=/tmp make`,
		`tool --bypass=true --compass:north`,
		`sort --key=2 file`,
		`npm install npm-check-updates`,
		`llm --max-tokens=500 prompt`,
		`export GOOGLE_APPLICATION_CREDENTIALS=/srv/key.json`,
		`ssh -i ~/.ssh/id_ed25519 host uptime`,
		`curl https://example.com:8443/path`,
		`go test ./... -run TestToken`,
	} {
		if CarriesCredential(cmd) {
			t.Errorf("a credential seen in %q", cmd)
		}
	}
}

func TestRuleForKeepsCredentialsOutOfGlobalRules(t *testing.T) {
	req := Request{Tool: "shell", Kind: KindExecute, Command: `mysql --password=hunter2 app`}
	if _, ok := RuleFor(req, "/p", ScopeGlobal); ok {
		t.Error("a rule everywhere was made for a command with a password")
	}
	// A session's rule is kept in its transcript, which has the command already.
	if r, ok := RuleFor(req, "/p", ScopeSession); !ok || r.Command != req.Command {
		t.Errorf("session rule = %+v, %v", r, ok)
	}
	plain := Request{Tool: "shell", Kind: KindExecute, Command: `mysql app`}
	if _, ok := RuleFor(plain, "/p", ScopeGlobal); !ok {
		t.Error("no rule for a command without one")
	}
}
