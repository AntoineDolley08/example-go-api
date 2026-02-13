docker run -d \
  --name go_api_postgres \
  -e POSTGRES_USER=api_user \
  -e POSTGRES_PASSWORD=api_password \
  -e POSTGRES_DB=go_api_db \
  -v pgdata_go_api:/var/lib/postgresql/data \
  -p 5432:5432 \
  postgres:16-alpine

docker rm go_api_postgres

# se connecter une première fois dans la db pour créer un user
sudo docker exec -it go_api_postgres psql -U api_user -d go_api_db

# se connecter en tant que l'user
sudo docker exec -it go_api_postgres psql -U greenlight -d greenlight
