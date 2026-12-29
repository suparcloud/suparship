package gitops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeliveryBinding(t *testing.T) {
	p := &Publisher{}
	dir := t.TempDir()
	write := func(file, data string) {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(p.layoutFile(dir, "telephony"), `{"dedicated":true,"isolated":true,"target":"phone","sourceScope":"voiceai","project":"telephony"}`)
	write(p.outputDir(dir, "_infra", "kargo", "kargo-voiceai-project.yaml"), `metadata:
  annotations:
    suparship.io/delivery-routes: '{"telephony":"phone"}'
`)
	if _, _, err := p.deliveryProject(dir, "voiceai", "telephony"); err == nil {
		t.Fatal("accepted missing destination")
	}
	write(p.outputDir(dir, "_infra", "kargo", "kargo-phone-project.yaml"), `metadata:
  annotations:
    suparship.io/source-application: voiceai/telephony
`)
	for app, want := range map[string]string{"telephony": "phone", "sibling": "voiceai"} {
		got, a, err := p.deliveryProject(dir, "voiceai", app)
		if got != want || err != nil || len(a) != 1 {
			t.Fatalf("%s %s %v %v", app, got, a, err)
		}
	}
	for native, want := range map[string]string{"phone": "promote phone to production", "": "promote voiceai/telephony to production"} {
		if got := promotionMessage("voiceai", "telephony", native, "production"); got != want {
			t.Fatal(got)
		}
	}
}
