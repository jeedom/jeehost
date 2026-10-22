FROM busybox:1.37.0
HEALTHCHECK --interval=1s --timeout=1s --start-period=1s --retries=5 CMD test -f /var/www/html/ready && test -f /var/lib/mysql/ready
CMD ["sh", "-c", "mkdir -p /var/www/html /var/lib/mysql; touch /var/www/html/ready /var/lib/mysql/ready; trap 'exit 0' TERM INT; httpd -f -p 80 -h /var/www/html & wait"]
