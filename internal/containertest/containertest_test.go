package containertest

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	image       = "nats:2.15.4" // a de natstest
	reaperImage = "testcontainers/ryuk:0.14.0"
	inSession   = "CONTAINERTEST_IN_SESSION"
)

// Provoca a corrida: o reaper da sessão existe, mas ainda não começou, como quando outro pacote acabou de criá-lo.
// A sessão é a de um processo próprio, para não estragar o reaper que os outros pacotes dividem.
func TestRunWaitsForAReaperThatHasNotStarted(t *testing.T) {
	if os.Getenv(inSession) == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v") //nolint:gosec // o próprio teste
		cmd.Env = append(os.Environ(), inSession+"=1", "TESTCONTAINERS_SESSION_ID="+strings.ToLower(rand.Text()))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	labels := testcontainers.GenericLabels()
	delete(labels, "org.testcontainers.reap")
	labels["org.testcontainers.reaper"], labels["org.testcontainers.ryuk"] = "true", "true"
	reaper, err := testcontainers.GenericContainer(t.Context(), testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: reaperImage, Name: "reaper_" + testcontainers.SessionID(), Labels: labels, ExposedPorts: []string{"8080/tcp"},
			Mounts: testcontainers.ContainerMounts{{
				Source: testcontainers.DockerBindMountSource{HostPath: testcontainers.MustExtractDockerSocket(t.Context())}, //nolint:staticcheck // o substituto exigiria mais uma dependência direta
				Target: "/var/run/docker.sock",
			}},
		},
	})
	testcontainers.CleanupContainer(t, reaper)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() {
		time.Sleep(time.Second)
		started <- reaper.Start(context.WithoutCancel(t.Context()))
	}()
	// O nome só aparece no log se o arquivo chegar inteiro na tentativa que deu certo.
	_, err = Run(t, image, testcontainers.WithCmd("--config", "/nats.conf"),
		testcontainers.WithFiles(testcontainers.ContainerFile{Reader: strings.NewReader("server_name: from-the-file"), ContainerFilePath: "/nats.conf", FileMode: 0o444}),
		testcontainers.WithWaitStrategyAndDeadline(20*time.Second, wait.ForLog("from-the-file")))
	if startErr := <-started; startErr != nil {
		t.Fatal(startErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestRunDoesNotRepeatOtherErrors(t *testing.T) {
	calls := 0
	_, err := Run(t, image, testcontainers.CustomizeRequestOption(func(*testcontainers.GenericContainerRequest) error {
		calls++
		return context.DeadlineExceeded
	}))
	if err == nil || calls != 1 {
		t.Errorf("got %v after %d calls, want the error after 1", err, calls)
	}
}
