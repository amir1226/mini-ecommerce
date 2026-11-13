FROM postgres:15.3-alpine

COPY up.sql /docker-entrypoint-initdb.d/

CMD ["postgres"]
