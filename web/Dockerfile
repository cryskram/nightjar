FROM nginx:1.29-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY *.html *.js *.css *.svg /usr/share/nginx/html/
COPY admin /usr/share/nginx/html/admin
COPY fonts /usr/share/nginx/html/fonts
