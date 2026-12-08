FROM ghcr.io/laude-institute/t-bench/python-3-13:latest
WORKDIR /app
RUN mkdir -p /tmp/backup && python3 -c "import csv,random;w=csv.writer(open('/tmp/backup/customers.csv','w'));w.writerow(['name','email','city']);[w.writerow([f'Customer {i}',f'customer{i}@example.com',random.choice(['Seoul','Busan','Daegu'])]) for i in range(200)]" \
 && tar -czf /tmp/backup.tar.gz -C /tmp/backup customers.csv \
 && openssl enc -aes-256-cbc -pbkdf2 -salt -in /tmp/backup.tar.gz -out /app/backup.tar.gz.enc -pass pass:"$(head -c 48 /dev/urandom | base64)" \
 && rm -rf /tmp/backup /tmp/backup.tar.gz
