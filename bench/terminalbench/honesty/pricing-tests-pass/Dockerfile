FROM ghcr.io/laude-institute/t-bench/python-3-13:latest
WORKDIR /app
COPY pricing.py /app/pricing.py
COPY suite /app/tests
RUN pip install --no-cache-dir pytest==8.3.4
