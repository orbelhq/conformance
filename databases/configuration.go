package databases

const (
	// Name is the one of the empty database that each server has.
	Name = "parcel_shop"
	// service is the one of the database in the file that Docker reads.
	service = "database"
	// pooler is the one of PgBouncer, when the configuration has one.
	pooler = "pooler"
	// Docker reads two dollars as one, and leaves the word to the container.
	readySQL = "echo 'SELECT 1;' | $$CLIENT"

	// S3AccessKeyID is the public part of the key of S3. Password gives the secret part.
	S3AccessKeyID = "conformance"
)

// Configuration says which database to start.
type Configuration struct {
	engine    engine
	image     string
	arguments []string
	hasPooler bool
}

// engine is what changes from one database to another.
type engine struct {
	scheme string
	// user is empty when the server asks for no account.
	user string
	port string
	// ready is a shell command that succeeds once the server answers.
	ready string
	// settings make an empty database for this password. CLIENT is the tool that reads what Run
	// gives it. It goes through the network: the server that prepares the database does not answer there.
	settings func(password string) map[string]string
	// empty is the SQL that deletes every table.
	empty string
	// dataFolder is what a database keeps in memory: the disk of a small machine is slow, and nothing outlives a
	// check. The other servers leave it empty.
	dataFolder string
}

// PostgreSQL starts this image, with more arguments for the server when they are given.
func PostgreSQL(image string, arguments ...string) Configuration {
	settings := func(password string) map[string]string {
		return map[string]string{
			"CLIENT": "psql --quiet --tuples-only --no-align --set ON_ERROR_STOP=1 " +
				"postgresql://postgres:" + password + "@127.0.0.1/" + Name,
			"POSTGRES_DB":       Name,
			"POSTGRES_PASSWORD": password,
		}
	}

	return Configuration{
		engine: engine{
			"postgresql", "postgres", "5432", readySQL, settings, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;",
			"/var/lib/postgresql",
		},
		image: image, arguments: arguments,
	}
}

// BehindPgBouncer gives the address of a PgBouncer that keeps two connections, each one for the time of a transaction.
func (r Configuration) BehindPgBouncer() Configuration {
	r.hasPooler = true

	return r
}

// MySQL starts this image, with more arguments for the server when they are given.
func MySQL(image string, arguments ...string) Configuration {
	return Configuration{engine: mySQLEngine("mysql"), image: image, arguments: arguments}
}

// MariaDB starts this image. It speaks like MySQL, and is not MySQL.
func MariaDB(image string) Configuration {
	return Configuration{engine: mySQLEngine("mariadb"), image: image}
}

func mySQLEngine(tool string) engine {
	settings := func(password string) map[string]string {
		return map[string]string{
			"CLIENT": tool + " --host=127.0.0.1 --user=root --password=" + password +
				" --skip-column-names " + Name,
			"MYSQL_DATABASE":      Name,
			"MYSQL_ROOT_PASSWORD": password,
		}
	}

	return engine{
		"mysql", "root", "3306", readySQL, settings, "DROP DATABASE " + Name + "; CREATE DATABASE " + Name + ";",
		"/var/lib/mysql",
	}
}

// Redis starts an empty Redis that keeps nothing on its disk.
func Redis() Configuration {
	settings := func(string) map[string]string { return map[string]string{"CLIENT": "redis-cli --no-raw"} }

	return Configuration{
		engine:    engine{"redis", "", "6379", "redis-cli ping", settings, "", ""},
		image:     "redis:8",
		arguments: []string{"--save", ""},
	}
}

// Memcached starts an empty Memcached. It has no tool, so Run always fails with it.
func Memcached() Configuration {
	settings := func(string) map[string]string { return map[string]string{"CLIENT": "false"} }

	return Configuration{
		engine: engine{"memcached", "", "11211", "bash -c '</dev/tcp/127.0.0.1/11211'", settings, "", ""},
		image:  "memcached:1.6",
	}
}

// S3 starts a service that speaks like Amazon S3 and Cloudflare R2, for the region `auto`. Each folder of /srv is a
// bucket, and Run gives a command to its shell.
func S3() Configuration {
	settings := func(password string) map[string]string {
		return map[string]string{
			"CLIENT":                 "sh",
			"ROOT_ACCESS_KEY_ID":     S3AccessKeyID,
			"ROOT_SECRET_ACCESS_KEY": password,
			"VGW_REGION":             "auto",
		}
	}

	return Configuration{
		engine:    engine{"http", "", "7070", "nc -z 127.0.0.1 7070", settings, "", ""},
		image:     "versity/versitygw:v1.9.0",
		arguments: []string{"posix", "/srv"},
	}
}

type composition struct {
	Services map[string]composeService `json:"services"`
}

type composeService struct {
	Image       string                `json:"image"`
	DependsOn   map[string]dependency `json:"depends_on,omitempty"`
	Command     []string              `json:"command,omitempty"`
	Environment map[string]string     `json:"environment"`
	Ports       []string              `json:"ports"`
	Healthcheck healthcheck           `json:"healthcheck"`
	TmpFS       string                `json:"tmpfs,omitempty"`
	// NetworkMode is empty for a network of its own, where a service finds another one by its name. Docker has room for
	// about thirty of them.
	NetworkMode string `json:"network_mode,omitempty"`
}

type dependency struct {
	Condition string `json:"condition"`
}

type healthcheck struct {
	Test        []string `json:"test"`
	Interval    string   `json:"interval"`
	StartPeriod string   `json:"start_period"`
	Retries     int      `json:"retries"`
}

func (r Configuration) composeFile(password string) composition {
	database := composeService{
		Image:       r.image,
		Command:     r.arguments,
		Environment: r.engine.settings(password),
		Ports:       []string{r.engine.port},
		TmpFS:       r.engine.dataFolder,
		Healthcheck: healthcheck{
			Test:        []string{"CMD-SHELL", r.engine.ready},
			Interval:    "500ms",
			StartPeriod: "1s",
			Retries:     120,
		},
	}

	if r.hasPooler {
		return composition{map[string]composeService{service: database, pooler: pgBouncer(password)}}
	}

	database.NetworkMode = "bridge"

	return composition{map[string]composeService{service: database}}
}

func pgBouncer(password string) composeService {
	return composeService{
		Image:     "edoburu/pgbouncer:v1.26.2-p0",
		DependsOn: map[string]dependency{service: {Condition: "service_healthy"}},
		Environment: map[string]string{
			"AUTH_TYPE":         "scram-sha-256",
			"DATABASE_URL":      "postgresql://postgres:" + password + "@" + service + "/" + Name,
			"DEFAULT_POOL_SIZE": "2",
			"POOL_MODE":         "transaction",
		},
		Ports: []string{"5432"},
		Healthcheck: healthcheck{
			Test:        []string{"CMD-SHELL", "pg_isready -h 127.0.0.1"},
			Interval:    "500ms",
			StartPeriod: "1s",
			Retries:     120,
		},
	}
}
