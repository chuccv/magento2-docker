package compose

import (
	"fmt"
	"strings"

	"github.com/chuccv/magento2-docker/internal/config"
	"github.com/chuccv/magento2-docker/internal/site"
)

const XHGuiConfig = `<?php
if (!isset($_GET['server_name']) && !empty($_SERVER['HTTP_X_MD_SITE'])) {
    $_GET['server_name'] = $_SERVER['HTTP_X_MD_SITE'];
    $_SERVER['QUERY_STRING'] = http_build_query($_GET);
}
return [
    'save.handler' => 'pdo',
    'pdo' => [
        'dsn' => 'sqlite:/data/xhgui.sqlite',
        'user' => null,
        'pass' => null,
        'table' => 'results',
        'tableWatch' => 'watches',
        'initSchema' => 'true',
    ],
    'run.view.filter.names' => ['Zend*', 'Composer*'],
    'upload.token' => '',
    'path.prefix' => null,
    'timezone' => getenv('TZ'),
    'date.format' => 'M jS H:i:s',
    'detail.count' => 6,
    'page.limit' => 25,
];
`

func pluginScript(bin string, extra []string) string {
	keep := strings.Join(append([]string{"analysis-icu", "analysis-phonetic"}, extra...), " ")
	return fmt.Sprintf("keep=' %[2]s '; for r in 1 2 3; do for p in $$(%[1]s list); do case \"$$keep\" in *\" $$p \"*) ;; *) %[1]s remove $$p >/dev/null 2>&1 ;; esac; done; done; for p in $$keep; do %[1]s list | grep -qx $$p || %[1]s install --batch $$p; done; ", bin, keep)
}

func RenderShared(searchVersions []string, cfg config.Config, p Paths) ([]byte, error) {
	ports := cfg.Ports
	bind := "127.0.0.1:"
	if cfg.BindAllInterfaces {
		bind = ""
	}
	entry := []struct {
		name string
		port int
	}{
		{"web", ports.HTTP},
		{"websecure", ports.HTTPS},
		{"mailpit", ports.MailpitHTTP},
		{"mailpit-secure", ports.MailpitHTTPS},
		{"xhgui", ports.XHGuiHTTP},
		{"xhgui-secure", ports.XHGuiHTTPS},
		{"phpmyadmin", ports.PhpMyAdminHTTP},
		{"phpmyadmin-secure", ports.PhpMyAdminHTTPS},
	}
	cmd := []string{
		"--providers.file.directory=/etc/traefik/dynamic",
		"--providers.file.watch=true",
	}
	var portMaps []string
	for _, e := range entry {
		cmd = append(cmd, fmt.Sprintf("--entrypoints.%s.address=:%d", e.name, e.port))
		portMaps = append(portMaps, fmt.Sprintf("%s%d:%d", bind, e.port, e.port))
	}
	cmd = append(cmd, "--entrypoints.web.forwardedHeaders.insecure=true")

	f := file{
		Services: map[string]service{
			"md-router": {
				Image:         "traefik:v3.3",
				ContainerName: "md-router",
				Restart:       "no",
				Command:       cmd,
				Ports:         portMaps,
				Volumes:       []string{p.Home + "/router/dynamic:/etc/traefik/dynamic", p.Home + "/certs:/certs:ro"},
				Networks:      []string{"md"},
			},
			"md-xhgui": {
				Image:         "ddev/ddev-xhgui:v1.25.2",
				ContainerName: "md-xhgui",
				Restart:       "no",
				Command:       []string{"sh", "-c", "chown www-data /data && nginx -g 'pid /dev/shm/nginx.pid;' && exec php-fpm"},
				ExtraHosts:    []string{"xhgui:127.0.0.1"},
				Volumes:       []string{"md-xhgui-data:/data", p.Home + "/shared/xhgui-config.php:/var/www/xhgui/config/config.php:ro"},
				Networks:      []string{"md"},
			},
		},
		Networks: map[string]network{"md": {Name: "md"}},
		Volumes:  map[string]volume{"md-xhgui-data": {}},
	}
	health := &healthcheck{Test: []string{"CMD-SHELL", "curl -fs 'localhost:9200/_cluster/health?wait_for_status=yellow&timeout=1s' || exit 1"}, Interval: "5s", Retries: 60, StartPeriod: "10s"}
	for _, key := range searchVersions {
		name := site.SearchContainer(key)
		if v, ok := strings.CutPrefix(key, "elasticsearch:"); ok {
			f.Services[name] = service{
				Image:         "elasticsearch:" + v,
				Entrypoint:    []string{"sh", "-c", pluginScript("./bin/elasticsearch-plugin", cfg.SearchPlugins) + "exec /bin/tini -- /usr/local/bin/docker-entrypoint.sh eswrapper"},
				ContainerName: name,
				Restart:       "no",
				Environment: []string{
					"discovery.type=single-node",
					"xpack.security.enabled=false",
					"ES_JAVA_OPTS=-Xms256m -Xmx512m",
				},
				Volumes:     []string{name + "-data:/usr/share/elasticsearch/data"},
				Networks:    []string{"md"},
				Healthcheck: health,
			}
		} else {
			f.Services[name] = service{
				Image:         "opensearchproject/opensearch:" + key,
				Entrypoint:    []string{"sh", "-c", pluginScript("./bin/opensearch-plugin", cfg.SearchPlugins) + "exec ./opensearch-docker-entrypoint.sh opensearch"},
				ContainerName: name,
				Restart:       "no",
				Environment: []string{
					"discovery.type=single-node",
					"DISABLE_INSTALL_DEMO_CONFIG=true",
					"DISABLE_SECURITY_PLUGIN=true",
					"OPENSEARCH_JAVA_OPTS=-Xms256m -Xmx512m",
				},
				Volumes:     []string{name + "-data:/usr/share/opensearch/data"},
				Networks:    []string{"md"},
				Healthcheck: health,
			}
		}
		f.Volumes[name+"-data"] = volume{}
	}
	return marshal(f)
}
