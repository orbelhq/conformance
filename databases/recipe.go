package databases

const (
	// name is the one of the empty database that each server has.
	name = "app"
	// service is the one of the database in the file that Docker reads.
	service = "database"
)

// Recipe says which database to start.
type Recipe struct {
	kind      kind
	image     string
	arguments []string
}

// kind is what changes from one database to another.
type kind struct {
	scheme string
	user   string
	port   string
	// settings make an empty database for this password. CLIENT is the tool that reads SQL on its input. It goes
	// through the network: the server that prepares the database does not answer there.
	settings func(password string) map[string]string
}

// PostgreSQL starts this image, with more arguments for the server when they are given.
func PostgreSQL(image string, arguments ...string) Recipe {
	settings := func(password string) map[string]string {
		return map[string]string{
			"CLIENT":            "psql --quiet --tuples-only --no-align --set ON_ERROR_STOP=1 postgresql://postgres:" + password + "@127.0.0.1/" + name,
			"POSTGRES_DB":       name,
			"POSTGRES_PASSWORD": password,
		}
	}

	return Recipe{kind{"postgresql", "postgres", "5432", settings}, image, arguments}
}

// MySQL starts this image, with more arguments for the server when they are given.
func MySQL(image string, arguments ...string) Recipe {
	return Recipe{likeMySQL("mysql"), image, arguments}
}

// MariaDB starts this image. It speaks like MySQL, and is not MySQL.
func MariaDB(image string) Recipe {
	return Recipe{likeMySQL("mariadb"), image, nil}
}

func likeMySQL(tool string) kind {
	settings := func(password string) map[string]string {
		return map[string]string{
			"CLIENT":              tool + " --host=127.0.0.1 --user=root --password=" + password + " --skip-column-names " + name,
			"MYSQL_DATABASE":      name,
			"MYSQL_ROOT_PASSWORD": password,
		}
	}

	return kind{"mysql", "root", "3306", settings}
}

type composition struct {
	Services map[string]container `json:"services"`
}

type container struct {
	Image       string            `json:"image"`
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment"`
	Ports       []string          `json:"ports"`
	Healthcheck healthcheck       `json:"healthcheck"`
}

type healthcheck struct {
	Test        []string `json:"test"`
	Interval    string   `json:"interval"`
	StartPeriod string   `json:"start_period"`
	Retries     int      `json:"retries"`
}

func (r Recipe) composition(password string) composition {
	return composition{map[string]container{service: {
		Image:       r.image,
		Command:     r.arguments,
		Environment: r.kind.settings(password),
		Ports:       []string{r.kind.port},
		// Docker reads two dollars as one, and leaves the word to the container.
		Healthcheck: healthcheck{Test: []string{"CMD-SHELL", "echo 'SELECT 1;' | $$CLIENT"}, Interval: "500ms", StartPeriod: "1s", Retries: 120},
	}}}
}
