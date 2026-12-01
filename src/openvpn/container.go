package openvpn

// The container (plan 56). One container, `cosmos-openvpn`, on a network of
// its own, `cosmos-openvpn`, with the least it needs: NET_ADMIN for the
// tunnel and its firewall, SETUID/SETGID to become nobody, the tun device,
// forwarding switched on in its own network namespace only, a read-only root
// file system and Cosmos's folder read-only. Its UDP port (and the
// compatibility server's, while it listens: plan 57) is published on IPv4
// only.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
)

// Names of the container and its network (variables for the end-to-end test).
var (
	ContainerName = "cosmos-openvpn"
	NetworkName   = "cosmos-openvpn"
)

// labelManaged marks the container and the network; the docker package
// leaves a network with it out of the local containers' (review 5)
const labelManaged = "cosmos-fork-openvpn"

// Image is what the container runs: the fork's image by digest (image.go);
// the tests and a development build may name another.
var Image = imageRef

// Docker is what this file needs of the Docker client.
type Docker interface {
	client.ContainerAPIClient
	client.NetworkAPIClient
	client.ImageAPIClient
}

func hostConfig(st State) (*container.HostConfig, nat.PortSet, error) {
	s := st.Settings
	ports := []int{s.Port}
	// the compatibility server's port only while it listens (plan 57)
	if CompatActive(s, st.Clients) {
		ports = append(ports, s.CompatPort)
	}
	bindings, exposed := nat.PortMap{}, nat.PortSet{}
	for _, p := range ports {
		port, err := nat.NewPort("udp", strconv.Itoa(p))
		if err != nil {
			return nil, nil, err
		}
		bindings[port] = []nat.PortBinding{{HostIP: "0.0.0.0", HostPort: strconv.Itoa(p)}}
		exposed[port] = struct{}{}
	}
	hc := &container.HostConfig{
		PortBindings:   bindings,
		CapDrop:        []string{"ALL"},
		CapAdd:         []string{"NET_ADMIN", "SETUID", "SETGID"},
		SecurityOpt:    []string{"no-new-privileges:true"},
		Sysctls:        map[string]string{"net.ipv4.ip_forward": "1"},
		ReadonlyRootfs: true,
		Tmpfs:          map[string]string{"/tmp": "rw,noexec,nosuid,size=4m", "/run": "rw,noexec,nosuid,size=4m"},
		Mounts: []mount.Mount{
			{Type: mount.TypeBind, Source: serverDir(), Target: confDir, ReadOnly: true},
			{Type: mount.TypeBind, Source: mgmtDir(), Target: "/run/openvpn-mgmt"},
		},
		RestartPolicy: container.RestartPolicy{Name: "unless-stopped"},
		LogConfig:     container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m", "max-file": "3"}},
	}
	hc.Resources.Devices = []container.DeviceMapping{{PathOnHost: "/dev/net/tun", PathInContainer: "/dev/net/tun", CgroupPermissions: "rwm"}}
	pids := int64(64)
	hc.Resources.PidsLimit = &pids
	hc.Resources.Memory = 128 << 20
	return hc, exposed, nil
}

// pull gets the image when it is not there.
func pull(ctx context.Context, d Docker, image string) error {
	if _, _, err := d.ImageInspectWithRaw(ctx, image); err == nil {
		return nil
	}
	rc, err := d.ImagePull(ctx, image, types.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("cannot download the VPN's image: %w", err)
	}
	defer rc.Close()
	_, err = io.Copy(io.Discard, rc)
	return err
}

func ensureNetwork(ctx context.Context, d Docker) error {
	list, err := d.NetworkList(ctx, types.NetworkListOptions{Filters: filters.NewArgs(filters.Arg("name", NetworkName))})
	if err != nil {
		return err
	}
	for _, n := range list {
		if n.Name == NetworkName {
			return nil
		}
	}
	_, err = d.NetworkCreate(ctx, NetworkName, types.NetworkCreate{Driver: "bridge", Labels: map[string]string{labelManaged: "true"}})
	return err
}

// Recreate removes the container if it exists and creates and starts it
// again from the state: a change of port or image needs it; other changes
// only need Reload.
func Recreate(ctx context.Context, d Docker) error {
	if !ImagePublished() {
		return errors.New("the VPN's image is not published yet: this build of Cosmos cannot install the VPN")
	}
	return RecreateWith(ctx, d, Image)
}

// RecreateWith is Recreate with a given image: the update's way back to
// the image that ran before (plan 58).
func RecreateWith(ctx context.Context, d Docker, image string) error {
	st, err := Load()
	if err != nil {
		return err
	}
	if err := pull(ctx, d, image); err != nil {
		return err
	}
	if err := ensureNetwork(ctx, d); err != nil {
		return err
	}
	if err := Remove(ctx, d, false); err != nil {
		return err
	}
	hc, ports, err := hostConfig(st)
	if err != nil {
		return err
	}
	cfg := &container.Config{
		Image:        image,
		ExposedPorts: ports,
		Labels: map[string]string{labelManaged: "true", "cosmos-auto-update": "false",
			"cosmos-icon": "", "cosmos-description": "OpenVPN server managed by Cosmos (plan 56)"},
	}
	netCfg := &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{NetworkName: {}}}
	if _, err := d.ContainerCreate(ctx, cfg, hc, netCfg, nil, ContainerName); err != nil {
		return fmt.Errorf("cannot create the VPN's container: %w", err)
	}
	if err := d.ContainerStart(ctx, ContainerName, container.StartOptions{}); err != nil {
		return fmt.Errorf("cannot start the VPN's container: %w", err)
	}
	_, err = Update(func(s *State) error { s.Installed = true; return nil })
	return err
}

// Remove removes the container (managed by Cosmos only: a container of
// the same name made by someone else is refused) and, with network, its
// network.
func Remove(ctx context.Context, d Docker, withNetwork bool) error {
	info, err := d.ContainerInspect(ctx, ContainerName)
	if err == nil {
		if info.Config == nil || info.Config.Labels[labelManaged] != "true" {
			return errors.New("a container named " + ContainerName + " exists that Cosmos did not make: rename or remove it first")
		}
		timeout := 10
		d.ContainerStop(ctx, ContainerName, container.StopOptions{Timeout: &timeout})
		if err := d.ContainerRemove(ctx, ContainerName, container.RemoveOptions{Force: true}); err != nil {
			return err
		}
	} else if !client.IsErrNotFound(err) {
		return err
	}
	if withNetwork {
		if err := d.NetworkRemove(ctx, NetworkName); err != nil && !client.IsErrNotFound(err) {
			return err
		}
	}
	return nil
}

// Reload makes the server read server.conf and the firewall again
// (SIGHUP: OpenVPN restarts inside, the open connections come back; the
// firewall is applied by restarting the container, which is what a change
// of the rules needs).
func Reload(ctx context.Context, d Docker) error {
	timeout := 10
	return d.ContainerRestart(ctx, ContainerName, container.StopOptions{Timeout: &timeout})
}

// ApplyFirewall makes the running container load firewall.rules again
// (after a client was added, changed, disabled or revoked): the open
// connections stay.
func ApplyFirewall(ctx context.Context, d Docker) error {
	id, err := d.ContainerExecCreate(ctx, ContainerName, types.ExecConfig{Cmd: []string{"/usr/local/bin/cosmos-openvpn", "--firewall"}, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return err
	}
	att, err := d.ContainerExecAttach(ctx, id.ID, types.ExecStartCheck{})
	if err != nil {
		return err
	}
	var out bytes.Buffer
	stdcopy.StdCopy(&out, &out, io.LimitReader(att.Reader, 64<<10))
	att.Close()
	ins, err := d.ContainerExecInspect(ctx, id.ID)
	if err != nil {
		return err
	}
	if ins.ExitCode != 0 {
		return fmt.Errorf("the VPN's firewall rules were not applied: %s", strings.TrimSpace(out.String()))
	}
	return nil
}

// RunningImage is the image the container was made from ("" when there
// is no container of Cosmos's).
func RunningImage(ctx context.Context, d Docker) (string, error) {
	info, err := d.ContainerInspect(ctx, ContainerName)
	if client.IsErrNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if info.Config == nil || info.Config.Labels[labelManaged] != "true" {
		return "", nil
	}
	return info.Config.Image, nil
}

// ContainerState is what the panel shows of the container.
type ContainerState struct {
	Exists  bool
	Running bool
	Status  string
	Started string
	Image   string
	Health  string `json:",omitempty"`
}

func Inspect(ctx context.Context, d Docker) ContainerState {
	info, err := d.ContainerInspect(ctx, ContainerName)
	if err != nil || info.State == nil {
		return ContainerState{}
	}
	cs := ContainerState{Exists: true, Running: info.State.Running, Status: info.State.Status, Started: info.State.StartedAt}
	if info.Config != nil {
		cs.Image = info.Config.Image
	}
	return cs
}

// Logs gives the container's last lines.
func Logs(ctx context.Context, d Docker, lines int) (string, error) {
	rc, err := d.ContainerLogs(ctx, ContainerName, container.LogsOptions{ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(lines)})
	if err != nil {
		return "", err
	}
	defer rc.Close()
	var out, errb bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &errb, io.LimitReader(rc, 1<<20)); err != nil {
		return "", err
	}
	return out.String() + errb.String(), nil
}

// genKey runs the image once to make a tls-crypt-v2 key (args: the
// entrypoint's --genkey-server or --genkey-client, with the server key on
// its input for the latter).
func genKey(ctx context.Context, d Docker, arg string, input string) (string, error) {
	return runOnce(ctx, d, Image, arg, input)
}

// runOnce runs an image once, without network or capabilities, with one
// argument of its entrypoint, and gives what it printed (at most 1 MiB).
func runOnce(ctx context.Context, d Docker, image, arg, input string) (string, error) {
	if err := pull(ctx, d, image); err != nil {
		return "", err
	}
	cfg := &container.Config{Image: image, Cmd: []string{arg}, OpenStdin: input != "", StdinOnce: true, AttachStdin: input != "",
		AttachStdout: true, AttachStderr: true, NetworkDisabled: true}
	hc := &container.HostConfig{CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, NetworkMode: "none", ReadonlyRootfs: true,
		Tmpfs: map[string]string{"/tmp": "rw,noexec,nosuid,size=1m"}}
	created, err := d.ContainerCreate(ctx, cfg, hc, nil, nil, "")
	if err != nil {
		return "", err
	}
	defer d.ContainerRemove(context.Background(), created.ID, container.RemoveOptions{Force: true})
	att, err := d.ContainerAttach(ctx, created.ID, container.AttachOptions{Stream: true, Stdin: input != "", Stdout: true, Stderr: true})
	if err != nil {
		return "", err
	}
	defer att.Close()
	if err := d.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return "", err
	}
	if input != "" {
		att.Conn.Write([]byte(input))
		att.CloseWrite()
	}
	var out, errb bytes.Buffer
	done := make(chan error, 1)
	go func() { _, err := stdcopy.StdCopy(&out, &errb, io.LimitReader(att.Reader, 1<<20)); done <- err }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		return "", errors.New("the VPN's image took too long to answer")
	}
	waitC, errC := d.ContainerWait(ctx, created.ID, container.WaitConditionNotRunning)
	select {
	case w := <-waitC:
		if w.StatusCode != 0 {
			return "", fmt.Errorf("the VPN's image failed (%s): %s", arg, strings.TrimSpace(errb.String()))
		}
	case err := <-errC:
		return "", err
	}
	return out.String(), nil
}

// UseDocker sets the key makers to run the image through d.
func UseDocker(d Docker) {
	genMu.Lock()
	defer genMu.Unlock()
	GenServerTC2 = func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return genKey(ctx, d, "--genkey-server", "")
	}
	GenClientTC2 = func(serverKey string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return genKey(ctx, d, "--genkey-client", serverKey)
	}
}
