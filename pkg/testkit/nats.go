package testkit

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/internal/natstest"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/secrets"
)

// Broker é o NATS com os fluxos, os leitores e as contas de produção. De natstest.Server vêm Addr, para pôr um
// Proxy na frente, Stop e Resume, que guardam os dados, e Wipe, que os perde.
//
// Para perder os eventos: Wipe, Setup e o republish do serviço.
//
// Para trocar a ordem em um leitor com 64 entregas ao mesmo tempo:
//
//  1. Antes de NATS, t.Setenv("RETRY_BASE", "30s"). Passado esse tempo, o broker entrega o primeiro também à segunda
//     cópia, e em uma máquina lenta os 2 s normais não bastam.
//  2. Ligue a primeira cópia do leitor por um Proxy, com NATS_URL. Quando Reader mostrar NumWaiting 1, chame Hold e
//     publique o primeiro evento.
//  3. Quando Reader mostrar NumAckPending 1, ligue a segunda cópia direto no broker. Ela recebe os seguintes.
//  4. Chame Release menos de 10 s depois de Hold: a primeira cópia recebe o primeiro evento. Passado esse tempo sem
//     notícia do broker, ela desiste da espera, e o evento só volta depois de RETRY_BASE.
type Broker struct {
	*natstest.Server
	services map[string]jetstream.JetStream
	env      []string
}

// NATS sobe o broker em um container só deste teste e o remove no fim. As chaves se juntam às de SECRETS_DIR, e
// NATS_URL aponta para ele. RETRY_BASE, se o teste a mudar, precisa estar no ambiente antes.
func NATS(t *testing.T) *Broker {
	t.Helper()
	b := &Broker{
		Server:   natstest.Start(t, filepath.Join(root(t), "deploy", "nats", "nats.conf")),
		services: map[string]jetstream.JetStream{},
	}
	dir := AddSecrets(t, nil)
	b.Secrets(t, dir)
	b.env = []string{"SECRETS_DIR=" + dir, "NATS_URL=tls://" + b.Addr()}
	b.Setup(t)
	// Já: depois o teste pode apontar NATS_URL para um proxy, e o que ele estraga é a conversa do produto, não esta.
	for _, service := range []string{"core-worker", "risk", "audit"} {
		nc, js, err := bus.Connect(t.Context(), service)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(nc.Close)
		b.services[service] = js
	}
	return b
}

// O compilador só deixa importar core/internal de dentro de core. O -overlay põe este programa lá sem criar o
// arquivo, e assim os fluxos têm uma definição só, a do produto.
const setupProgram = `package main

import (
	"context"
	"log"

	"flowbank/core/internal/messaging"
	"flowbank/pkg/platform/bus"
)

func main() {
	nc, js, err := bus.Connect(context.Background(), "nats-setup")
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	if err := messaging.Setup(context.Background(), js); err != nil {
		log.Fatal(err)
	}
}
`

// Setup cria os fluxos e os leitores, como o nats-setup do produto. NATS já o chama; depois de Wipe, é o teste.
func (b *Broker) Setup(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	source, overlay := filepath.Join(dir, "main.go"), filepath.Join(dir, "overlay.json")
	virtual := filepath.Join(root(t), "core", "internal", "messaging", "testkitsetup", "main.go")
	replace, err := json.Marshal(map[string]map[string]string{"Replace": {virtual: source}})
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{source: []byte(setupProgram), overlay: replace} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// shortcut: programa só de teste; trocar pelo comando nats-setup do binário core quando ele existir
	cmd := exec.CommandContext(t.Context(), "go", "run", "-overlay", overlay, "flowbank/core/internal/messaging/testkitsetup") //nolint:gosec // argumentos montados acima
	cmd.Env = append(os.Environ(), b.env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("testkit: criar os fluxos: %v\n%s", err, out)
	}
}

// Publish grava o evento no broker, na ordem das chamadas, com o Seq que ele tiver e como o serviço dono do Type.
// Cada chamada usa outro Nats-Msg-Id: publicar o mesmo evento de novo passa pelo filtro de repetidos. Com Raw, vai
// esse texto exato.
func (b *Broker) Publish(t *testing.T, e messages.Event) {
	t.Helper()
	body := e.Raw
	if body == nil {
		var err error
		if body, err = json.Marshal(e); err != nil {
			t.Fatal(err)
		}
	}
	service, _, _ := strings.Cut(e.Type, ".")
	if service == "core" {
		service = "core-worker"
	}
	if _, err := b.as(t, service).Publish(t.Context(), e.Type, body, jetstream.WithMsgID(uuid.NewString())); err != nil {
		t.Fatalf("testkit: publicar %s: %v", e.Type, err)
	}
}

// Reader diz como está um leitor: "audit", "risk", "notifications" ou "core", o que lê os retornos. NumPending são
// os que ele ainda não recebeu; NumAckPending, os recebidos e não confirmados; NumWaiting, os pedidos à espera.
func (b *Broker) Reader(t *testing.T, name string) *jetstream.ConsumerInfo {
	t.Helper()
	service, stream := "core-worker", "CORE"
	switch name {
	case "audit", "risk":
		service = name
	case "core":
		stream = "FEEDBACK"
	}
	c, err := b.as(t, service).Consumer(t.Context(), stream, name)
	if err != nil {
		t.Fatalf("testkit: leitor %s: %v", name, err)
	}
	return c.CachedInfo()
}

// as espera a conexão do serviço, que volta sozinha depois de Resume e de Wipe.
func (b *Broker) as(t *testing.T, service string) jetstream.JetStream {
	t.Helper()
	js, ok := b.services[service]
	if !ok {
		t.Fatalf("testkit: o serviço %q não publica", service)
	}
	for deadline := time.Now().Add(10 * time.Second); !js.Conn().IsConnected(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("testkit: %s sem conexão com o NATS", service)
		}
	}
	return js
}

// AddSecrets põe SECRETS_DIR, até o fim do teste, em uma pasta nova com o que a anterior tinha e com files. Os
// ca.crt se somam, para um processo confiar em todos os servidores do teste.
func AddSecrets(t *testing.T, files map[string][]byte) (dir string) {
	t.Helper()
	dir = t.TempDir()
	merged := map[string][]byte{}
	if before := os.Getenv("SECRETS_DIR"); before != "" {
		entries, err := os.ReadDir(before)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if merged[e.Name()], err = os.ReadFile(filepath.Join(before, e.Name())); err != nil { //nolint:gosec // pasta dada pelo próprio teste
				t.Fatal(err)
			}
		}
	}
	for name, content := range files {
		if name == "ca.crt" && !bytes.Contains(merged[name], content) {
			content = append(merged[name], content...)
		} else if name == "ca.crt" {
			continue
		}
		merged[name] = content
	}
	for name, content := range merged {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SECRETS_DIR", dir)
	return dir
}

// OnlySecrets copia de SECRETS_DIR só os segredos pedidos para uma pasta nova, sem mudar SECRETS_DIR. Passe-a a Start
// como "SECRETS_DIR="+dir, com o que servicos.md dá ao processo: assim, ler o segredo de outro falha como no Compose.
func OnlySecrets(t *testing.T, names ...string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for _, name := range names {
		content, err := secrets.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
