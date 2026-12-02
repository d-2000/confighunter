package main

import (
	"log"
)

func main() {
	// Worker loop is intentionally not enabled until the durable job model lands.
	log.Println("ConfigHunter worker foundation: no jobs registered; exiting")
}
